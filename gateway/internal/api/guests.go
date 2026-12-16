package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/mythezone/navidrome-music-room/gateway/internal/auth"
	"github.com/mythezone/navidrome-music-room/gateway/internal/domain"
)

const (
	guestShareLifetime = 24 * time.Hour
	guestShareRenewal  = 12 * time.Hour
	guestPlaylistLimit = 200
)

type guestEntry struct {
	guest        domain.Guest
	shareExpires time.Time
}

type roomGuestState struct {
	joining  int                  // redeems in flight; the state stays while any is
	lastLive map[string]time.Time // inviter (lower case) -> last time live

	// sync guards the playlist fields. A dropped state's playlist has been
	// deleted and is never recreated.
	sync       sync.Mutex
	playlistID string
	tracks     []string
	synced     bool
	dropped    bool
}

// roomState returns the room's guest state, creating it. Call with mu held.
func (g *guestRegistry) roomState(roomID string) *roomGuestState {
	state := g.rooms[roomID]
	if state == nil {
		state = &roomGuestState{lastLive: map[string]time.Time{}}
		g.rooms[roomID] = state
		g.dirty[roomID] = true
	}
	return state
}

// guestRegistry holds every live guest. No guest session is persisted: a
// gateway restart ends them all.
type guestRegistry struct {
	mu     sync.Mutex
	guests map[string]*guestEntry
	rooms  map[string]*roomGuestState
	dirty  map[string]bool
	poke   chan struct{}
}

func newGuestRegistry() *guestRegistry {
	return &guestRegistry{
		guests: map[string]*guestEntry{}, rooms: map[string]*roomGuestState{},
		dirty: map[string]bool{}, poke: make(chan struct{}, 1),
	}
}

func (g *guestRegistry) get(guestID string) (domain.Guest, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.guests[guestID]
	if !ok {
		return domain.Guest{}, false
	}
	return entry.guest, true
}

func (g *guestRegistry) inRoom(roomID string) []domain.Guest {
	g.mu.Lock()
	defer g.mu.Unlock()
	result := make([]domain.Guest, 0)
	for _, entry := range g.guests {
		if entry.guest.RoomID == roomID {
			result = append(result, entry.guest)
		}
	}
	slices.SortFunc(result, func(a, b domain.Guest) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return result
}

func (g *guestRegistry) isGuest(username string) bool {
	if !strings.HasPrefix(username, domain.GuestUsernamePrefix) {
		return false
	}
	_, ok := g.get(strings.TrimPrefix(username, domain.GuestUsernamePrefix))
	return ok
}

func (g *guestRegistry) markDirty(roomID string) {
	g.mu.Lock()
	if _, ok := g.rooms[roomID]; ok {
		g.dirty[roomID] = true
	}
	g.mu.Unlock()
	select {
	case g.poke <- struct{}{}:
	default:
	}
}

// withoutGuests drops guest usernames from a hub online set, for the member
// accounting that should not count guests.
func (s *Server) withoutGuests(online map[string]bool) map[string]bool {
	for username := range online {
		if s.guests.isGuest(username) {
			delete(online, username)
		}
	}
	return online
}

func (s *Server) guestMembers(roomID string) []domain.Member {
	online := s.hub.OnlineUsers(roomID)
	result := make([]domain.Member, 0)
	for _, guest := range s.guests.inRoom(roomID) {
		result = append(result, guestMember(guest, online[guest.Username]))
	}
	return result
}

func guestMember(guest domain.Guest, online bool) domain.Member {
	member := domain.Member{
		RoomID: guest.RoomID, Username: guest.Username, DisplayName: guest.DisplayName, Role: domain.RoleGuest,
		Active: true, Online: online, GuestID: guest.GuestID, InvitedBy: guest.InvitedBy, InvitedByName: guest.InvitedByName,
		JoinedAt: guest.CreatedAt, LastSeenAt: guest.CreatedAt,
	}
	if online {
		member.ListeningMode = "together"
		member.LastSeenAt = time.Now().UTC()
	}
	return member
}

// guestRoomMember resolves a guest session to its synthetic room member.
func (s *Server) guestRoomMember(session domain.Session, roomID string) (domain.Member, error) {
	if session.Guest == nil || session.Guest.RoomID != roomID {
		return domain.Member{}, domain.NewError(403, "room_member_required", "Room membership is required")
	}
	guest, ok := s.guests.get(session.Guest.GuestID)
	if !ok {
		return domain.Member{}, domain.NewError(403, "guest_ended", "This guest session has ended")
	}
	return guestMember(guest, false), nil
}

type redeemGuestRequest struct {
	RoomID      string `json:"roomID"`
	Link        string `json:"link"`
	DisplayName string `json:"displayName"`
}

func (s *Server) redeemGuest(w http.ResponseWriter, r *http.Request) {
	if !s.broker.Enabled() {
		writeError(w, domain.NewError(503, "guests_unconfigured", "The gateway has no guest account configured"))
		return
	}
	if err := s.sessions.RequireFreshLease(r.Context()); err != nil {
		writeError(w, err)
		return
	}
	var input redeemGuestRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, err)
		return
	}
	if domain.ValidateID(input.RoomID) != nil || !validGuestLink(input.Link) {
		writeError(w, domain.NewError(400, "guest_link_invalid", "Guest link is invalid"))
		return
	}
	name, err := normalizeGuestName(input.DisplayName)
	if err != nil {
		writeError(w, err)
		return
	}
	room, inviterName, err := s.resolveGuestLink(r.Context(), input.Link)
	if err == nil && room.RoomID != input.RoomID {
		err = domain.NewError(404, "guest_link_invalid", "Guest link is invalid")
	}
	if err != nil {
		writeError(w, err)
		return
	}
	if room.Status != domain.RoomOpen {
		writeError(w, domain.NewError(409, "room_closed", "Room is closed"))
		return
	}
	if !room.GuestsEnabled {
		writeError(w, domain.NewError(403, "guests_disabled", "Guests are disabled in this room"))
		return
	}
	if name != "" {
		if err := s.guestNameAvailable(r.Context(), room.RoomID, name); err != nil {
			writeError(w, err)
			return
		}
	}
	inviter, err := s.eligibleInviter(r.Context(), room.RoomID, inviterName)
	if err != nil {
		writeError(w, err)
		return
	}
	guestFolders, err := s.broker.Folders(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	folders := make([]int, 0)
	for _, folder := range room.MusicFolderIDs {
		if domain.ContainsFolder(guestFolders, folder) {
			folders = append(folders, folder)
		}
	}
	if len(folders) == 0 {
		writeError(w, domain.NewError(503, "guest_library_unavailable", "The guest account cannot access this room's music folders"))
		return
	}
	if name == "" {
		if name, err = s.generatedGuestName(r.Context(), room.RoomID); err != nil {
			writeError(w, err)
			return
		}
	}
	guestID, err := domain.NewID()
	if err != nil {
		writeError(w, err)
		return
	}
	s.guests.mu.Lock()
	s.guests.roomState(room.RoomID).joining++
	s.guests.mu.Unlock()
	defer func() {
		s.guests.mu.Lock()
		s.guests.rooms[room.RoomID].joining--
		s.guests.mu.Unlock()
	}()
	playlistID, err := s.syncGuestPlaylist(r.Context(), room.RoomID)
	if err != nil {
		writeError(w, err)
		return
	}
	expires := time.Now().UTC().Add(guestShareLifetime)
	shareID, err := s.broker.CreateShare(r.Context(), playlistID, auth.GuestShareDescription+guestID, expires)
	if err != nil {
		writeError(w, err)
		return
	}
	guest := domain.Guest{
		GuestID: guestID, RoomID: room.RoomID, Username: domain.GuestUsernamePrefix + guestID,
		DisplayName: name, InvitedBy: inviter.Username, InvitedByName: inviter.DisplayName, ShareID: shareID,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.store.RecordGuest(r.Context(), guest); err != nil {
		_ = s.broker.DeleteShare(context.WithoutCancel(r.Context()), shareID)
		writeError(w, err)
		return
	}
	s.guests.mu.Lock()
	s.guests.guests[guestID] = &guestEntry{guest: guest, shareExpires: expires}
	state := s.guests.rooms[room.RoomID]
	if _, ok := state.lastLive[strings.ToLower(inviter.Username)]; !ok {
		// A new guest gets a full idle period before their inviter must play.
		state.lastLive[strings.ToLower(inviter.Username)] = time.Now()
	}
	s.guests.mu.Unlock()
	token, session, err := s.sessions.AddGuest(guest, folders)
	if err != nil {
		s.endGuest(context.WithoutCancel(r.Context()), guestID, "")
		writeError(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), inviter.Username, room.RoomID, "guest.joined", map[string]string{"guestID": guestID, "displayName": name})
	s.broadcastPresence(r, room.RoomID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"sessionToken": token, "expiresAt": session.ExpiresAt, "user": session.User, "guest": guest, "room": room,
		"navidromeBaseURL": s.sessions.NavidromePublic(), "gatewayBaseURL": s.sessions.GatewayPublic(),
	})
}

// guestLinkLength is the length of a guest link code: base62 from an
// HMAC-SHA256, about 59 bits.
const guestLinkLength = 10

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// guestLink is the code that lets a visitor with no Navidrome login join as a
// member's guest. It is derived, not stored: bumping the room's guest link
// epoch changes every member's code.
func (s *Server) guestLink(room domain.Room, username string) string {
	mac := hmac.New(sha256.New, []byte(s.config.GuestLinkKey))
	fmt.Fprintf(mac, "guest-link\x00%s\x00%s\x00%d", room.RoomID, strings.ToLower(username), room.GuestLinkEpoch)
	value := new(big.Int).SetBytes(mac.Sum(nil))
	base := big.NewInt(int64(len(base62)))
	digit := new(big.Int)
	code := make([]byte, guestLinkLength)
	for index := range code {
		value.DivMod(value, base, digit)
		code[index] = base62[digit.Int64()]
	}
	return string(code)
}

func validGuestLink(code string) bool {
	if len(code) != guestLinkLength {
		return false
	}
	for _, char := range code {
		if !strings.ContainsRune(base62, char) {
			return false
		}
	}
	return true
}

// resolveGuestLink returns the room and member a guest link code admits
// guests for, while that code is current.
func (s *Server) resolveGuestLink(ctx context.Context, code string) (domain.Room, string, error) {
	invalid := domain.NewError(404, "guest_link_invalid", "Guest link is invalid")
	if !validGuestLink(code) {
		return domain.Room{}, "", invalid
	}
	roomID, username, epoch, err := s.store.GuestLink(ctx, domain.TokenHash(code))
	if err != nil {
		return domain.Room{}, "", err
	}
	room, err := s.store.GetRoom(ctx, roomID)
	if err != nil {
		return domain.Room{}, "", invalid
	}
	if epoch != room.GuestLinkEpoch || !hmac.Equal([]byte(s.guestLink(room, username)), []byte(code)) {
		return domain.Room{}, "", invalid
	}
	return room, username, nil
}

// redirectGuestLink sends a short guest link, /join/guest/{code}, to its room
// with the code in the fragment.
func (s *Server) redirectGuestLink(w http.ResponseWriter, r *http.Request) {
	if !s.inviteLimiter.Allow(s.rateLimitPrincipal(r)) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Too many requests", http.StatusTooManyRequests)
		return
	}
	code := r.PathValue("code")
	room, _, err := s.resolveGuestLink(r.Context(), code)
	if err != nil {
		http.Error(w, "This guest link is invalid or has ended.", http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// Relative, so reverse-proxy prefixes such as /music-room are kept.
	w.Header().Set("Location", "../"+room.RoomID+"/#guest="+code)
	w.WriteHeader(http.StatusSeeOther)
}

// getGuestLink gives a member the guest token to put on the room link they share.
func (s *Server) getGuestLink(w http.ResponseWriter, r *http.Request) {
	session, room, member, err := s.requireRoomAccess(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	if session.Guest != nil || member == nil {
		writeError(w, domain.NewError(403, "room_member_required", "Only room members can invite guests"))
		return
	}
	if !room.GuestsEnabled {
		writeError(w, domain.NewError(403, "guests_disabled", "Guests are disabled in this room"))
		return
	}
	if !s.broker.Enabled() {
		writeError(w, domain.NewError(503, "guests_unconfigured", "The gateway has no guest account configured"))
		return
	}
	if _, err := s.broker.Folders(r.Context()); err != nil {
		writeError(w, err)
		return
	}
	code := s.guestLink(room, member.Username)
	if err := s.store.SaveGuestLink(r.Context(), domain.TokenHash(code), room.RoomID, member.Username, room.GuestLinkEpoch); err != nil {
		writeError(w, err)
		return
	}
	share := *s.config.GatewayPublic
	share.Path = strings.TrimRight(share.Path, "/") + "/join/guest/" + code
	share.RawQuery, share.Fragment = "", ""
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"guestLink": code, "shareURL": share.String()})
}

// eligibleInviter returns the inviter's membership while they may still have
// guests: authorized by the plugin and an active room member.
func (s *Server) eligibleInviter(ctx context.Context, roomID, username string) (domain.Member, error) {
	allowed, err := s.sessions.Allowlisted(ctx, username)
	if err != nil {
		return domain.Member{}, err
	}
	if !allowed {
		return domain.Member{}, domain.NewError(403, "guest_inviter_unavailable", "The member who invited this guest can no longer have guests")
	}
	member, err := s.store.ActiveMember(ctx, roomID, username)
	if err != nil {
		return domain.Member{}, domain.NewError(403, "guest_inviter_unavailable", "The member who invited this guest can no longer have guests")
	}
	return member, nil
}

func normalizeGuestName(raw string) (string, error) {
	name := strings.Join(strings.Fields(raw), " ")
	if len([]rune(name)) > 32 {
		return "", domain.NewError(400, "guest_name_invalid", "Guest name must contain at most 32 characters")
	}
	for _, char := range name {
		if unicode.IsControl(char) {
			return "", domain.NewError(400, "guest_name_invalid", "Guest name contains invalid characters")
		}
	}
	return name, nil
}

func (s *Server) guestNameAvailable(ctx context.Context, roomID, name string) error {
	return s.guestNameFree(ctx, roomID, name, "")
}

// guestNameFree reports whether name is free for a guest, ignoring the guest
// with exceptGuestID, who may keep their own name.
func (s *Server) guestNameFree(ctx context.Context, roomID, name, exceptGuestID string) error {
	members, err := s.store.ListMembers(ctx, roomID)
	if err != nil {
		return err
	}
	for _, member := range members {
		if strings.EqualFold(member.DisplayName, name) || strings.EqualFold(member.Username, name) {
			return domain.NewError(409, "guest_name_taken", "A member already uses this name")
		}
	}
	for _, guest := range s.guests.inRoom(roomID) {
		if guest.GuestID != exceptGuestID && strings.EqualFold(guest.DisplayName, name) {
			return domain.NewError(409, "guest_name_taken", "A guest already uses this name")
		}
	}
	return nil
}

var (
	guestAdjectives = []string{"amber", "brisk", "calm", "dusky", "eager", "fuzzy", "gentle", "hazy", "jolly", "keen", "lucky", "mellow", "nimble", "quiet", "rosy", "sunny", "tidy", "velvet", "witty", "zesty"}
	guestNouns      = []string{"otter", "falcon", "maple", "comet", "badger", "heron", "lynx", "pebble", "fox", "willow", "panda", "raven", "koala", "cedar", "dolphin", "finch", "moose", "tiger", "walrus", "yak"}
)

func randomIndex(n int) int {
	value, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(value.Int64())
}

func (s *Server) generatedGuestName(ctx context.Context, roomID string) (string, error) {
	for range 20 {
		name := guestAdjectives[randomIndex(len(guestAdjectives))] + "-" + guestNouns[randomIndex(len(guestNouns))] + "-" + big.NewInt(int64(10+randomIndex(90))).String()
		if s.guestNameAvailable(ctx, roomID, name) == nil {
			return name, nil
		}
	}
	return "", domain.NewError(409, "guest_name_taken", "Could not pick a free guest name")
}

// endGuest removes a guest everywhere: registry, session, socket, and their
// Navidrome share, so the next stream request fails. Reason is the audit
// action suffix; empty skips the audit record.
func (s *Server) endGuest(ctx context.Context, guestID, reason string) {
	s.guests.mu.Lock()
	entry, ok := s.guests.guests[guestID]
	if ok {
		delete(s.guests.guests, guestID)
		s.guests.forgetInviterIfLast(entry.guest)
	}
	s.guests.mu.Unlock()
	if !ok {
		return
	}
	guest := entry.guest
	if err := s.store.EndGuests(ctx, guestID); err != nil {
		s.logger.Warn("guest end record failed", "room_id", guest.RoomID, "guest_id", guestID, "error", err)
	}
	s.sessions.RevokeGuest(guestID)
	s.hub.KickUser(guest.RoomID, guest.Username)
	if err := s.broker.DeleteShare(ctx, guest.ShareID); err != nil {
		s.logger.Warn("guest share delete failed", "room_id", guest.RoomID, "guest_id", guestID, "error", err)
	}
	if reason != "" {
		_ = s.store.Audit(ctx, guest.InvitedBy, guest.RoomID, "guest.ended", map[string]string{"guestID": guestID, "reason": reason})
	}
	if members, err := s.roomMembers(ctx, guest.RoomID); err == nil {
		s.hub.Broadcast(guest.RoomID, domain.Event{Type: "presence", Payload: map[string]any{"members": members}})
	}
}

// forgetInviterIfLast drops the inviter's liveness once their last guest in
// the room has gone, so a guest they invite later gets a full idle period.
// Call with mu held.
func (g *guestRegistry) forgetInviterIfLast(ended domain.Guest) {
	for _, entry := range g.guests {
		if entry.guest.RoomID == ended.RoomID && domain.EqualUsername(entry.guest.InvitedBy, ended.InvitedBy) {
			return
		}
	}
	if state := g.rooms[ended.RoomID]; state != nil {
		delete(state.lastLive, strings.ToLower(ended.InvitedBy))
	}
}

// endGuestsWhere ends every guest the predicate selects.
func (s *Server) endGuestsWhere(ctx context.Context, reason string, selected func(domain.Guest) bool) int {
	s.guests.mu.Lock()
	var ids []string
	for id, entry := range s.guests.guests {
		if selected(entry.guest) {
			ids = append(ids, id)
		}
	}
	s.guests.mu.Unlock()
	for _, id := range ids {
		s.endGuest(ctx, id, reason)
	}
	return len(ids)
}

func (s *Server) endInviterGuests(ctx context.Context, roomID, inviter, reason string) {
	s.endGuestsWhere(ctx, reason, func(guest domain.Guest) bool {
		return guest.RoomID == roomID && domain.EqualUsername(guest.InvitedBy, inviter)
	})
}

type renameGuestRequest struct {
	DisplayName string `json:"displayName"`
}

// renameGuest lets a guest change their own display name. Chat messages
// already sent keep the name they were sent under.
func (s *Server) renameGuest(w http.ResponseWriter, r *http.Request) {
	session, room, _, err := s.requireRoomAccess(r, true)
	if err != nil {
		writeError(w, err)
		return
	}
	if session.Guest == nil {
		writeError(w, domain.NewError(403, "guest_session_required", "Only guests rename themselves here"))
		return
	}
	var input renameGuestRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, err)
		return
	}
	name, err := normalizeGuestName(input.DisplayName)
	if err == nil && name == "" {
		err = domain.NewError(400, "guest_name_invalid", "Guest name must not be empty")
	}
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.guestNameFree(r.Context(), room.RoomID, name, session.Guest.GuestID); err != nil {
		writeError(w, err)
		return
	}
	s.guests.mu.Lock()
	entry, ok := s.guests.guests[session.Guest.GuestID]
	if ok {
		entry.guest.DisplayName = name
	}
	s.guests.mu.Unlock()
	if !ok {
		writeError(w, domain.NewError(403, "guest_ended", "This guest session has ended"))
		return
	}
	s.sessions.RenameGuest(session.Guest.GuestID, name)
	if err := s.store.RenameGuest(r.Context(), session.Guest.GuestID, name); err != nil {
		s.logger.Warn("guest rename record failed", "guest_id", session.Guest.GuestID, "error", err)
	}
	_ = s.store.Audit(r.Context(), session.Guest.InvitedBy, room.RoomID, "guest.renamed", map[string]string{"guestID": session.Guest.GuestID, "displayName": name})
	s.broadcastPresence(r, room.RoomID)
	writeJSON(w, http.StatusOK, entry.guest)
}

func (s *Server) removeGuest(w http.ResponseWriter, r *http.Request) {
	session, room, _, err := s.requireRoomAccess(r, true)
	if err != nil {
		writeError(w, err)
		return
	}
	guest, ok := s.guests.get(r.PathValue("guest_id"))
	if !ok || guest.RoomID != room.RoomID {
		writeError(w, domain.NewError(404, "guest_not_found", "Guest was not found"))
		return
	}
	self := session.Guest != nil && session.Guest.GuestID == guest.GuestID
	if !self && !domain.EqualUsername(session.User.Username, guest.InvitedBy) && requireManager(session, room) != nil {
		writeError(w, domain.NewError(403, "guest_remove_forbidden", "Only the inviter, the room owner or an administrator can remove this guest"))
		return
	}
	reason := "removed"
	if self {
		reason = "left"
	}
	s.endGuest(r.Context(), guest.GuestID, reason)
	w.WriteHeader(http.StatusNoContent)
}

// endAllGuests is the room's kill switch: every guest ends and every member's
// guest link changes, so the old links cannot be reused.
func (s *Server) endAllGuests(w http.ResponseWriter, r *http.Request) {
	session, room, _, err := s.requireRoomAccess(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	if session.Guest != nil || requireManager(session, room) != nil {
		writeError(w, domain.NewError(403, "room_manager_required", "Room owner or Navidrome administrator permission is required"))
		return
	}
	if err := s.store.RevokeGuestLinks(r.Context(), room.RoomID, session.User.Username); err != nil {
		writeError(w, err)
		return
	}
	ended := s.endGuestsWhere(r.Context(), "killed", func(guest domain.Guest) bool { return guest.RoomID == room.RoomID })
	_ = s.store.Audit(r.Context(), session.User.Username, room.RoomID, "guest.killed", map[string]int{"guests": ended})
	writeJSON(w, http.StatusOK, map[string]int{"endedGuests": ended})
}

// guestMedia gives a guest the stream URL of every track their share holds:
// the previous track, the current one and the pending queue.
func (s *Server) guestMedia(w http.ResponseWriter, r *http.Request) {
	session, room, _, err := s.requireRoomAccess(r, true)
	if err != nil {
		writeError(w, err)
		return
	}
	if session.Guest == nil {
		writeError(w, domain.NewError(403, "guest_session_required", "Only guests use share streams"))
		return
	}
	guest, ok := s.guests.get(session.Guest.GuestID)
	if !ok {
		writeError(w, domain.NewError(403, "guest_ended", "This guest session has ended"))
		return
	}
	tokens, err := s.broker.ShareStreams(r.Context(), guest.ShareID)
	if err != nil {
		writeError(w, err)
		return
	}
	base := strings.TrimRight(s.sessions.NavidromePublic(), "/") + "/share/s/"
	tracks := make(map[string]string, len(tokens))
	for id, token := range tokens {
		tracks[id] = base + token
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"roomID": room.RoomID, "tracks": tracks})
}

// guestMetadata answers a guest's read-only OpenSubsonic call as the guest
// account, in the OpenSubsonic envelope.
func (s *Server) guestMetadata(w http.ResponseWriter, r *http.Request) {
	session, _, _, err := s.requireRoomAccess(r, true)
	if err != nil {
		writeError(w, err)
		return
	}
	if session.Guest == nil {
		writeError(w, domain.NewError(403, "guest_session_required", "Members query Navidrome directly"))
		return
	}
	body, err := s.broker.Metadata(r.Context(), r.PathValue("method"), r.URL.Query())
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(`{"subsonic-response":`))
	_, _ = w.Write(body)
	_, _ = w.Write([]byte("}"))
}

// roomTrackIDs returns the tracks the room's guest playlist holds: one
// previous track, the current track, and the pending queue in play order.
func (s *Server) roomTrackIDs(ctx context.Context, roomID string) ([]string, domain.PlaybackState, error) {
	playback, err := s.store.Playback(ctx, roomID)
	if err != nil {
		return nil, domain.PlaybackState{}, err
	}
	history, err := s.store.History(ctx, roomID, 3, 0)
	if err != nil {
		return nil, playback, err
	}
	queue, err := s.store.ListQueue(ctx, roomID)
	if err != nil {
		return nil, playback, err
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(queue)+3)
	add := func(id string) {
		if id != "" && !seen[id] && len(ids) < guestPlaylistLimit {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, entry := range history {
		if playback.CurrentTrack == nil || entry.Track.ID != playback.CurrentTrack.ID {
			add(entry.Track.ID)
			break
		}
	}
	if playback.CurrentTrack != nil {
		add(playback.CurrentTrack.ID)
	}
	if playback.NextTrack != nil {
		add(playback.NextTrack.ID)
	}
	for _, entry := range queue {
		add(entry.Track.ID)
	}
	return ids, playback, nil
}

// syncGuestPlaylist brings the room's guest playlist in step with the room,
// creating it on first use, and returns its ID. It tells guests to refetch
// their stream URLs when the tracks change. A room with no guest state has no
// playlist.
func (s *Server) syncGuestPlaylist(ctx context.Context, roomID string) (string, error) {
	s.guests.mu.Lock()
	state := s.guests.rooms[roomID]
	delete(s.guests.dirty, roomID)
	s.guests.mu.Unlock()
	if state == nil {
		return "", nil
	}
	state.sync.Lock()
	defer state.sync.Unlock()
	if state.dropped {
		return "", nil
	}
	if state.playlistID == "" {
		id, err := s.broker.CreatePlaylist(ctx, auth.GuestPlaylistName+roomID)
		if err != nil {
			return "", err
		}
		state.playlistID = id
	}
	ids, _, err := s.roomTrackIDs(ctx, roomID)
	if err != nil {
		return "", err
	}
	changed := !state.synced || !slices.Equal(ids, state.tracks)
	if changed {
		if err := s.broker.SetPlaylist(ctx, state.playlistID, ids); err != nil {
			return "", err
		}
		state.tracks, state.synced = ids, true
		s.notifyGuestMedia(roomID, "")
	}
	return state.playlistID, nil
}

// dropGuestRoom deletes the guest playlist of a room whose state the sweep
// has removed.
func (s *Server) dropGuestRoom(ctx context.Context, roomID string, state *roomGuestState) {
	state.sync.Lock()
	defer state.sync.Unlock()
	state.dropped = true
	if state.playlistID == "" {
		return
	}
	if err := s.broker.DeletePlaylist(ctx, state.playlistID); err != nil {
		s.logger.Warn("guest playlist delete failed", "room_id", roomID, "error", err)
	}
}

// notifyGuestMedia tells a room's guests, or one guest, to refetch stream URLs.
func (s *Server) notifyGuestMedia(roomID, guestUsername string) {
	s.hub.BroadcastUsers(func(username string) bool {
		if guestUsername != "" {
			return username == guestUsername
		}
		if !strings.HasPrefix(username, domain.GuestUsernamePrefix) {
			return false
		}
		guest, ok := s.guests.get(strings.TrimPrefix(username, domain.GuestUsernamePrefix))
		return ok && guest.RoomID == roomID
	}, domain.Event{Type: "guest_media", Payload: map[string]string{"roomID": roomID}})
}

// RunGuests keeps guest playlists in step with their rooms, renews shares and
// ends guests whose inviter has gone idle or lost access.
func (s *Server) RunGuests(ctx context.Context) {
	if err := s.store.EndGuests(ctx); err != nil {
		s.logger.Warn("guest records not closed", "error", err)
	}
	if !s.broker.Enabled() {
		return
	}
	s.cleanupGuestLeftovers(ctx)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.guests.poke:
			s.syncDirtyGuestRooms(ctx)
		case <-ticker.C:
			s.syncDirtyGuestRooms(ctx)
			s.sweepGuests(ctx)
		}
	}
}

// cleanupGuestLeftovers deletes shares and playlists left by an earlier
// gateway process: no guest survives a restart, so none of them is live. An
// administrator account would list every user's shares, so cleanup refuses one.
func (s *Server) cleanupGuestLeftovers(ctx context.Context) {
	if _, err := s.broker.Folders(ctx); err != nil {
		s.logger.Warn("guest share cleanup skipped", "error", err)
		return
	}
	shares, err := s.broker.GatewayShares(ctx)
	if err != nil {
		s.logger.Warn("guest share cleanup failed", "error", err)
		return
	}
	for _, id := range shares {
		if err := s.broker.DeleteShare(ctx, id); err != nil {
			s.logger.Warn("guest share delete failed", "share_id", id, "error", err)
		}
	}
	if len(shares) > 0 {
		s.logger.Info("deleted guest shares from an earlier run", "count", len(shares))
	}
	playlists, err := s.broker.GatewayPlaylists(ctx)
	if err != nil {
		s.logger.Warn("guest playlist cleanup failed", "error", err)
		return
	}
	for _, id := range playlists {
		if err := s.broker.DeletePlaylist(ctx, id); err != nil {
			s.logger.Warn("guest playlist delete failed", "playlist_id", id, "error", err)
		}
	}
}

func (s *Server) syncDirtyGuestRooms(ctx context.Context) {
	s.guests.mu.Lock()
	rooms := make([]string, 0, len(s.guests.dirty))
	for roomID := range s.guests.dirty {
		rooms = append(rooms, roomID)
	}
	s.guests.mu.Unlock()
	for _, roomID := range rooms {
		if _, err := s.syncGuestPlaylist(ctx, roomID); err != nil {
			s.logger.Warn("guest playlist sync failed", "room_id", roomID, "error", err)
		}
	}
}

func (s *Server) sweepGuests(ctx context.Context) {
	s.guests.mu.Lock()
	byRoom := map[string]map[string]bool{}
	var renew []*guestEntry
	now := time.Now()
	for _, entry := range s.guests.guests {
		if byRoom[entry.guest.RoomID] == nil {
			byRoom[entry.guest.RoomID] = map[string]bool{}
		}
		byRoom[entry.guest.RoomID][entry.guest.InvitedBy] = true
		if entry.shareExpires.Sub(now) < guestShareRenewal {
			copied := *entry
			renew = append(renew, &copied)
		}
	}
	dropped := map[string]*roomGuestState{}
	for roomID, state := range s.guests.rooms {
		if byRoom[roomID] == nil && state.joining == 0 {
			dropped[roomID] = state
			delete(s.guests.rooms, roomID)
			delete(s.guests.dirty, roomID)
		}
	}
	s.guests.mu.Unlock()
	for roomID, state := range dropped {
		s.dropGuestRoom(ctx, roomID, state)
	}

	for _, entry := range renew {
		expires := time.Now().UTC().Add(guestShareLifetime)
		if err := s.broker.ExtendShare(ctx, entry.guest.ShareID, expires); err != nil {
			s.logger.Warn("guest share renewal failed", "guest_id", entry.guest.GuestID, "error", err)
			continue
		}
		s.guests.mu.Lock()
		if current := s.guests.guests[entry.guest.GuestID]; current != nil {
			current.shareExpires = expires
		}
		s.guests.mu.Unlock()
		s.notifyGuestMedia(entry.guest.RoomID, entry.guest.Username)
	}

	for roomID, inviters := range byRoom {
		room, err := s.store.GetRoom(ctx, roomID)
		var roomError *domain.Error
		if err != nil && !(errors.As(err, &roomError) && roomError.Code == "room_not_found") {
			s.logger.Warn("guest room check failed", "room_id", roomID, "error", err)
			continue
		}
		if err != nil || room.Status != domain.RoomOpen || !room.GuestsEnabled {
			s.endGuestsWhere(ctx, "room_unavailable", func(guest domain.Guest) bool { return guest.RoomID == roomID })
			continue
		}
		playback, err := s.store.Playback(ctx, roomID)
		if err != nil {
			s.logger.Warn("guest liveness check failed", "room_id", roomID, "error", err)
			continue
		}
		online := s.hub.OnlineUsers(roomID)
		for inviter := range inviters {
			if _, err := s.eligibleInviter(ctx, roomID, inviter); err != nil {
				var roomError *domain.Error
				if errors.As(err, &roomError) && roomError.Code == "guest_inviter_unavailable" {
					s.endInviterGuests(ctx, roomID, inviter, "inviter_unavailable")
				}
				continue
			}
			key := strings.ToLower(inviter)
			live := inviterLive(inviter, playback, online)
			s.guests.mu.Lock()
			state := s.guests.rooms[roomID]
			idle := false
			if state != nil {
				if live {
					state.lastLive[key] = now
				} else if last, ok := state.lastLive[key]; !ok || now.Sub(last) > time.Duration(room.GuestIdleMinutes)*time.Minute {
					idle = true
					delete(state.lastLive, key)
				}
			}
			s.guests.mu.Unlock()
			if idle {
				s.endInviterGuests(ctx, roomID, inviter, "inviter_idle")
			}
		}
	}
}

// inviterLive reports whether the room is playing with the inviter in it:
// their room page is connected, in any listening mode. A paused or empty room
// is idle for everyone.
func inviterLive(inviter string, playback domain.PlaybackState, online map[string]bool) bool {
	if playback.Status != domain.PlaybackPlaying {
		return false
	}
	for username := range online {
		if domain.EqualUsername(username, inviter) {
			return true
		}
	}
	return false
}

func (s *Server) broadcastPresence(r *http.Request, roomID string) {
	members, err := s.membersWithPresence(r, roomID)
	if err != nil {
		return
	}
	s.hub.Broadcast(roomID, domain.Event{Type: "presence", Payload: map[string]any{"members": members}})
}
