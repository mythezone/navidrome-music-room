package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mythezone/navidrome-music-room/gateway/internal/domain"
)

const fakeGuestUsername = "musicroom-guest"

// fakeGuestNavidrome answers the OpenSubsonic and share calls the gateway
// makes as the guest account.
type fakeGuestNavidrome struct {
	mu        sync.Mutex
	playlist  []string
	playlists map[string]string // id -> name
	shares    map[string]time.Time
	nextID    int
	admin     bool
	version   string
}

func newFakeGuestNavidrome() *fakeGuestNavidrome {
	return &fakeGuestNavidrome{
		version:   "0.65.0 (test)",
		shares:    map[string]time.Time{"stale": time.Now()},
		playlists: map[string]string{"stale-playlist": "Music Room guests old-room", "own": "Road trip"},
	}
}

func (f *fakeGuestNavidrome) playlistIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]string, 0, len(f.playlists))
	for id := range f.playlists {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (f *fakeGuestNavidrome) liveShares() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]string, 0, len(f.shares))
	for id := range f.shares {
		ids = append(ids, id)
	}
	return ids
}

func (f *fakeGuestNavidrome) tracks() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.playlist)
}

func streamToken(trackID string) string {
	claims, _ := json.Marshal(map[string]string{"id": trackID, "sid": "share"})
	return "eyJhbGciOiJIUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"
}

func (f *fakeGuestNavidrome) handle(w http.ResponseWriter, r *http.Request) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(r.URL.Path, "/share/") && strings.HasSuffix(r.URL.Path, "/m3u") {
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/share/"), "/m3u")
		if _, ok := f.shares[id]; !ok {
			http.Error(w, "Share not found", http.StatusNotFound)
			return true
		}
		fmt.Fprint(w, "#EXTM3U\n")
		for _, track := range f.playlist {
			fmt.Fprintf(w, "#EXTINF:180,Artist - %s\nhttp://internal:4533/share/s/%s\n", track, streamToken(track))
		}
		return true
	}
	query := r.URL.Query()
	if query.Get("u") != fakeGuestUsername {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	ok := func(body string) {
		if body != "" {
			body = "," + body
		}
		fmt.Fprintf(w, `{"subsonic-response":{"status":"ok","serverVersion":%q%s}}`, f.version, body)
	}
	switch strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/rest/"), ".view") {
	case "getUser":
		ok(fmt.Sprintf(`"user":{"username":"musicroom-guest","adminRole":%v,"folder":[1]}`, f.admin))
	case "getPlaylists":
		entries := []string{}
		for id, name := range f.playlists {
			entries = append(entries, fmt.Sprintf(`{"id":%q,"name":%q,"owner":%q}`, id, name, fakeGuestUsername))
		}
		ok(`"playlists":{"playlist":[` + strings.Join(entries, ",") + `]}`)
	case "createPlaylist":
		id := query.Get("playlistId")
		if id != "" {
			f.playlist = query["songId"]
		} else {
			f.nextID++
			id = fmt.Sprintf("playlist%d", f.nextID)
			f.playlists[id] = query.Get("name")
		}
		ok(fmt.Sprintf(`"playlist":{"id":%q}`, id))
	case "deletePlaylist":
		delete(f.playlists, query.Get("id"))
		ok("")
	case "createShare":
		f.nextID++
		id := fmt.Sprintf("share%d", f.nextID)
		f.shares[id] = time.Now()
		ok(fmt.Sprintf(`"shares":{"share":[{"id":%q}]}`, id))
	case "getShares":
		entries := []string{}
		for id := range f.shares {
			entries = append(entries, fmt.Sprintf(`{"id":%q,"description":"Music Room guest x"}`, id))
		}
		ok(`"shares":{"share":[` + strings.Join(entries, ",") + `]}`)
	case "updateShare":
		ok("")
	case "deleteShare":
		delete(f.shares, query.Get("id"))
		ok("")
	case "getSong":
		ok(`"song":{"id":"track-e2e","title":"E2E Track","artist":"MusicMate","album":"Integration","duration":180}`)
	case "search3":
		if folder := query.Get("musicFolderId"); folder != "" && folder != "1" {
			fmt.Fprint(w, `{"subsonic-response":{"status":"failed","error":{"code":0,"message":"wrong folder"}}}`)
			return true
		}
		ok(`"searchResult3":{"song":[{"id":"track-e2e","title":"E2E Track"}]}`)
	default:
		fmt.Fprint(w, `{"subsonic-response":{"status":"failed","error":{"code":0,"message":"unexpected"}}}`)
	}
	return true
}

type guestRedeem struct {
	SessionToken string       `json:"sessionToken"`
	Guest        domain.Guest `json:"guest"`
	User         domain.User  `json:"user"`
}

func guestLink(t *testing.T, f apiFixture, roomID, token string) string {
	t.Helper()
	var link struct {
		GuestLink string `json:"guestLink"`
	}
	f.expectJSON(t, "GET", "/api/v1/rooms/"+roomID+"/guest-link", token, nil, 200, &link)
	return link.GuestLink
}

func redeemGuest(t *testing.T, f apiFixture, roomID, link, name string, status int) guestRedeem {
	t.Helper()
	var redeemed guestRedeem
	f.expectJSON(t, "POST", "/api/v1/guests/redeem", "", map[string]any{"roomID": roomID, "link": link, "displayName": name}, status, &redeemed)
	return redeemed
}

func waitFor(t *testing.T, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestGuestShareCleanupRefusesAdminAccount(t *testing.T) {
	f, _, _, _ := communityFixture(t)
	f.guestNavidrome.mu.Lock()
	f.guestNavidrome.admin = true
	f.guestNavidrome.mu.Unlock()
	f.api.cleanupGuestLeftovers(t.Context())
	if !slices.Contains(f.guestNavidrome.liveShares(), "stale") || !slices.Contains(f.guestNavidrome.playlistIDs(), "stale-playlist") {
		t.Fatal("cleanup deleted shares or playlists as an administrator account")
	}
}

func TestGuestsRefuseOldNavidrome(t *testing.T) {
	f, room, admin, member := communityFixture(t)
	f.guestNavidrome.mu.Lock()
	f.guestNavidrome.version = "0.63.2 (test)"
	f.guestNavidrome.mu.Unlock()
	f.api.cleanupGuestLeftovers(t.Context())
	if !slices.Contains(f.guestNavidrome.liveShares(), "stale") {
		t.Fatal("cleanup ran against an unsupported Navidrome")
	}
	roomPath := "/api/v1/rooms/" + room.RoomID
	f.expectJSON(t, "PATCH", roomPath, admin, map[string]any{"guestsEnabled": true}, 200, nil)
	var refused struct {
		Error struct{ Code string } `json:"error"`
	}
	f.expectJSON(t, "GET", roomPath+"/guest-link", member, nil, 503, &refused)
	if refused.Error.Code != "guest_navidrome_unsupported" {
		t.Fatalf("guest link on old Navidrome: %#v", refused)
	}
}

func TestGuestLifecycle(t *testing.T) {
	f, room, admin, member := communityFixture(t)
	go f.api.RunGuests(t.Context())
	waitFor(t, "stale share cleanup", func() bool { return !slices.Contains(f.guestNavidrome.liveShares(), "stale") })
	waitFor(t, "stale playlist cleanup", func() bool { return slices.Equal(f.guestNavidrome.playlistIDs(), []string{"own"}) })
	roomPath := "/api/v1/rooms/" + room.RoomID

	f.expectJSON(t, "GET", roomPath+"/guest-link", member, nil, 403, nil)
	f.expectJSON(t, "PATCH", roomPath, admin, map[string]any{"guestsEnabled": true}, 200, nil)
	link := guestLink(t, f, room.RoomID, member)
	if link == guestLink(t, f, room.RoomID, admin) || len(link) != guestLinkLength {
		t.Fatalf("guest links are not per member: %q", link)
	}
	// A guest link cannot make a member.
	f.expectJSON(t, "POST", "/api/v1/invites/redeem", f.exchange(t, "member2"), map[string]any{"roomID": room.RoomID, "invite": link}, 400, nil)
	redeemGuest(t, f, room.RoomID, strings.Repeat("A", guestLinkLength), "", 404)

	// The short link redirects to the room with the code in the fragment.
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	short, err := noFollow.Get(f.server.URL + "/join/guest/" + link)
	if err != nil {
		t.Fatal(err)
	}
	short.Body.Close()
	if short.StatusCode != 303 || short.Header.Get("Location") != "../"+room.RoomID+"/#guest="+link {
		t.Fatalf("short guest link redirect: %d %q", short.StatusCode, short.Header.Get("Location"))
	}
	missing, err := noFollow.Get(f.server.URL + "/join/guest/" + strings.Repeat("A", guestLinkLength))
	if err != nil {
		t.Fatal(err)
	}
	missing.Body.Close()
	if missing.StatusCode != 404 {
		t.Fatalf("unknown short guest link: %d", missing.StatusCode)
	}

	redeemGuest(t, f, room.RoomID, link, "member", 409)
	guest := redeemGuest(t, f, room.RoomID, link, "", 200)
	if guest.Guest.InvitedBy != "member" || !strings.HasPrefix(guest.User.Username, domain.GuestUsernamePrefix) || guest.Guest.DisplayName == "" {
		t.Fatalf("guest is not bound to the inviter: %#v", guest)
	}

	var snapshot domain.Snapshot
	f.expectJSON(t, "GET", roomPath+"/snapshot", guest.SessionToken, nil, 200, &snapshot)
	if snapshot.Self.Role != domain.RoleGuest || snapshot.Permissions.CanManage {
		t.Fatalf("guest snapshot self is wrong: %#v", snapshot.Self)
	}
	listed := slices.IndexFunc(snapshot.Members, func(m domain.Member) bool { return m.GuestID == guest.Guest.GuestID })
	if listed < 0 || snapshot.Members[listed].InvitedByName != "Member" {
		t.Fatalf("guest is not listed as the member's guest: %#v", snapshot.Members)
	}

	f.expectJSON(t, "GET", roomPath+"/guest-link", guest.SessionToken, nil, 403, nil)
	// A guest renames themselves; names still may not clash, and only guests use this.
	f.expectJSON(t, "PUT", roomPath+"/guest/name", guest.SessionToken, map[string]any{"displayName": "Member"}, 409, nil)
	f.expectJSON(t, "PUT", roomPath+"/guest/name", guest.SessionToken, map[string]any{"displayName": " "}, 400, nil)
	f.expectJSON(t, "PUT", roomPath+"/guest/name", member, map[string]any{"displayName": "Robin"}, 403, nil)
	f.expectJSON(t, "PUT", roomPath+"/guest/name", guest.SessionToken, map[string]any{"displayName": "Robin"}, 200, nil)
	f.expectJSON(t, "GET", roomPath+"/snapshot", guest.SessionToken, nil, 200, &snapshot)
	if snapshot.Self.DisplayName != "Robin" {
		t.Fatalf("rename did not reach the guest's own session: %#v", snapshot.Self)
	}
	f.expectJSON(t, "PUT", roomPath+"/guest/name", guest.SessionToken, map[string]any{"displayName": "Robin"}, 200, nil)
	f.expectJSON(t, "POST", roomPath+"/playback", guest.SessionToken, map[string]any{"command": "play", "expectedRevision": 0}, 403, nil)
	f.expectJSON(t, "POST", roomPath+"/queue/tracks", guest.SessionToken, map[string]any{"track": map[string]any{"id": "track-e2e", "musicFolderID": 1}}, 201, nil)
	waitFor(t, "guest playlist sync", func() bool { return slices.Contains(f.guestNavidrome.tracks(), "track-e2e") })

	var media struct {
		Tracks map[string]string `json:"tracks"`
	}
	f.expectJSON(t, "GET", roomPath+"/guest/media", guest.SessionToken, nil, 200, &media)
	if !strings.HasPrefix(media.Tracks["track-e2e"], "https://music.example.test/share/s/") {
		t.Fatalf("guest stream URL is wrong: %#v", media.Tracks)
	}
	f.expectJSON(t, "GET", roomPath+"/guest/media", member, nil, 403, nil)
	f.expectJSON(t, "GET", roomPath+"/guest/subsonic/search3?query=e2e&musicFolderId=1", guest.SessionToken, nil, 200, nil)
	f.expectJSON(t, "GET", roomPath+"/guest/subsonic/search3?query=e2e", guest.SessionToken, nil, 200, nil)
	f.expectJSON(t, "GET", roomPath+"/guest/subsonic/stream?id=track-e2e", guest.SessionToken, nil, 403, nil)
	f.expectJSON(t, "GET", roomPath+"/guest/subsonic/getCoverArt?id=x", guest.SessionToken, nil, 403, nil)

	// The owner removes the guest: the session and the share end.
	f.expectJSON(t, "DELETE", roomPath+"/guests/"+guest.Guest.GuestID, admin, nil, 204, nil)
	f.expectJSON(t, "GET", roomPath+"/snapshot", guest.SessionToken, nil, 401, nil)
	if shares := f.guestNavidrome.liveShares(); len(shares) != 0 {
		t.Fatalf("removed guest's share survives: %v", shares)
	}

	// The kill switch ends every guest and changes every member's link.
	second := redeemGuest(t, f, room.RoomID, link, "Pat", 200)
	f.expectJSON(t, "DELETE", roomPath+"/guests", member, nil, 403, nil)
	f.expectJSON(t, "DELETE", roomPath+"/guests", admin, nil, 200, nil)
	f.expectJSON(t, "GET", roomPath+"/snapshot", second.SessionToken, nil, 401, nil)
	redeemGuest(t, f, room.RoomID, link, "", 404)

	// Turning guests off does the same, and turning them back on keeps old links dead.
	link = guestLink(t, f, room.RoomID, member)
	third := redeemGuest(t, f, room.RoomID, link, "", 200)
	f.expectJSON(t, "PATCH", roomPath, admin, map[string]any{"guestsEnabled": false}, 200, nil)
	f.expectJSON(t, "GET", roomPath+"/snapshot", third.SessionToken, nil, 401, nil)
	redeemGuest(t, f, room.RoomID, link, "", 404)
	f.expectJSON(t, "PATCH", roomPath, admin, map[string]any{"guestsEnabled": true}, 200, nil)
	redeemGuest(t, f, room.RoomID, link, "", 404)
	redeemGuest(t, f, room.RoomID, guestLink(t, f, room.RoomID, member), "", 200)
}

func TestGuestsEndWhenInviterIdleOrRemoved(t *testing.T) {
	f, room, admin, member := communityFixture(t)
	roomPath := "/api/v1/rooms/" + room.RoomID
	f.expectJSON(t, "PATCH", roomPath, admin, map[string]any{"guestsEnabled": true, "guestIdleMinutes": 1}, 200, nil)
	// The inviter opens the room before it plays, so the presence their page
	// reports is "paused"; following the room keeps their guests regardless.
	connection := f.connectWebSocket(t, room.RoomID, member)
	_ = connection.WriteJSON(map[string]any{"type": "presence", "listeningMode": "together", "listeningStatus": "paused"})
	link := guestLink(t, f, room.RoomID, member)
	guest := redeemGuest(t, f, room.RoomID, link, "", 200)
	f.expectJSON(t, "POST", roomPath+"/queue/tracks", member, map[string]any{"track": map[string]any{"id": "track-e2e", "musicFolderID": 1}}, 201, nil)

	backdate := func() {
		f.api.guests.mu.Lock()
		f.api.guests.rooms[room.RoomID].lastLive["member"] = time.Now().Add(-2 * time.Minute)
		f.api.guests.mu.Unlock()
	}
	playback := func(command string) {
		var current domain.PlaybackState
		f.expectJSON(t, "GET", roomPath+"/snapshot", admin, nil, 200, &struct {
			Playback *domain.PlaybackState `json:"playback"`
		}{&current})
		f.expectJSON(t, "POST", roomPath+"/playback", admin, map[string]any{"command": command, "expectedRevision": current.Revision}, 200, nil)
	}

	playback("play")
	backdate()
	f.api.sweepGuests(t.Context())
	f.expectJSON(t, "GET", roomPath+"/snapshot", guest.SessionToken, nil, 200, nil)

	// A paused room past the idle time ends the guest.
	playback("pause")
	backdate()
	f.api.sweepGuests(t.Context())
	f.expectJSON(t, "GET", roomPath+"/snapshot", guest.SessionToken, nil, 401, nil)

	// So does an inviter who left the room page while it plays.
	playback("play")
	second := redeemGuest(t, f, room.RoomID, link, "", 200)
	_ = connection.Close()
	waitFor(t, "inviter offline", func() bool { return !f.api.hub.OnlineUsers(room.RoomID)["member"] })
	backdate()
	f.api.sweepGuests(t.Context())
	f.expectJSON(t, "GET", roomPath+"/snapshot", second.SessionToken, nil, 401, nil)

	// Removing the inviter ends their guests at once.
	another := redeemGuest(t, f, room.RoomID, link, "", 200)
	f.expectJSON(t, "DELETE", roomPath+"/members/member", admin, nil, 204, nil)
	f.expectJSON(t, "GET", roomPath+"/snapshot", another.SessionToken, nil, 401, nil)
}

func TestGuestsStayOutOfMemberData(t *testing.T) {
	f, room, admin, member := communityFixture(t)
	roomPath := "/api/v1/rooms/" + room.RoomID
	f.expectJSON(t, "PATCH", roomPath, admin, map[string]any{"guestsEnabled": true, "allowMemberSkip": true}, 200, nil)
	link := guestLink(t, f, room.RoomID, member)
	guest := redeemGuest(t, f, room.RoomID, link, "Robin", 200)
	f.expectJSON(t, "POST", roomPath+"/queue/tracks", guest.SessionToken, map[string]any{"track": map[string]any{"id": "track-e2e", "musicFolderID": 1}}, 201, nil)
	f.expectJSON(t, "POST", roomPath+"/chat", guest.SessionToken, map[string]any{"body": "hello"}, 201, nil)

	// Guests never skip, even when members may.
	var snapshot domain.Snapshot
	f.expectJSON(t, "GET", roomPath+"/snapshot", guest.SessionToken, nil, 200, &snapshot)
	if snapshot.Permissions.CanSkip {
		t.Fatal("guest snapshot allows skipping")
	}
	f.expectJSON(t, "POST", roomPath+"/playback", guest.SessionToken, map[string]any{"command": "next", "expectedRevision": snapshot.Playback.Revision}, 403, nil)

	for _, period := range []string{"all", "day"} {
		rankings, err := f.store.Rankings(t.Context(), room.RoomID, period)
		if err != nil {
			t.Fatal(err)
		}
		for _, ranks := range [][]domain.MemberRank{rankings.Requested, rankings.Listened, rankings.Chat} {
			for _, rank := range ranks {
				if strings.HasPrefix(rank.Username, domain.GuestUsernamePrefix) {
					t.Fatalf("%s rankings list a guest: %#v", period, rank)
				}
			}
		}
	}
	f.expectJSON(t, "GET", roomPath+"/members/"+guest.User.Username+"/profile", member, nil, 404, nil)

	// Once the last guest has gone, the sweep deletes the room's playlist.
	if len(f.guestNavidrome.playlistIDs()) != 3 {
		t.Fatalf("no guest playlist was made: %v", f.guestNavidrome.playlistIDs())
	}
	f.expectJSON(t, "DELETE", roomPath+"/guests/"+guest.Guest.GuestID, guest.SessionToken, nil, 204, nil)
	f.api.sweepGuests(t.Context())
	if len(f.guestNavidrome.playlistIDs()) != 2 {
		t.Fatalf("guest playlist survives its last guest: %v", f.guestNavidrome.playlistIDs())
	}
}

// A guest who left by removal takes the inviter's liveness with them, so the
// inviter's next guest gets a full idle period.
func TestGuestInviterLivenessResetsWithLastGuest(t *testing.T) {
	f, room, admin, member := communityFixture(t)
	roomPath := "/api/v1/rooms/" + room.RoomID
	f.expectJSON(t, "PATCH", roomPath, admin, map[string]any{"guestsEnabled": true, "guestIdleMinutes": 1}, 200, nil)
	link := guestLink(t, f, room.RoomID, member)
	first := redeemGuest(t, f, room.RoomID, link, "", 200)
	f.api.guests.mu.Lock()
	f.api.guests.rooms[room.RoomID].lastLive["member"] = time.Now().Add(-2 * time.Minute)
	f.api.guests.mu.Unlock()
	f.expectJSON(t, "DELETE", roomPath+"/guests/"+first.Guest.GuestID, member, nil, 204, nil)
	second := redeemGuest(t, f, room.RoomID, link, "", 200)
	f.api.sweepGuests(t.Context())
	f.expectJSON(t, "GET", roomPath+"/snapshot", second.SessionToken, nil, 200, nil)
}
