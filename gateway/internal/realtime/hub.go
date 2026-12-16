package realtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mythezone/navidrome-music-room/gateway/internal/domain"
)

type emptyRoomCallback func(context.Context, string)

type client struct {
	connection *websocket.Conn
	username   string
	writeMu    sync.Mutex
}

type Hub struct {
	mu          sync.RWMutex
	rooms       map[string]map[*client]struct{}
	listening   map[string]map[string]domain.MemberListeningState
	emptyTimers map[string]*time.Timer
	emptyDelay  time.Duration
	onEmpty     emptyRoomCallback
	logger      *slog.Logger
	observer    func(roomID string, event domain.Event)
}

// SetObserver registers a callback for every room broadcast. Set it before
// serving; it must not block.
func (h *Hub) SetObserver(observer func(roomID string, event domain.Event)) { h.observer = observer }

func NewHub(delay time.Duration, onEmpty emptyRoomCallback, logger *slog.Logger) *Hub {
	return &Hub{
		rooms:     map[string]map[*client]struct{}{},
		listening: map[string]map[string]domain.MemberListeningState{},
		emptyTimers: map[string]*time.Timer{},
		emptyDelay: delay, onEmpty: onEmpty, logger: logger,
	}
}

func (h *Hub) Serve(ctx context.Context, roomID, username string, connection *websocket.Conn, initial any) {
	item := &client{connection: connection, username: username}
	h.add(roomID, item)
	defer h.remove(roomID, item)
	_ = connection.SetReadDeadline(time.Now().Add(75 * time.Second))
	connection.SetPongHandler(func(string) error {
		return connection.SetReadDeadline(time.Now().Add(75 * time.Second))
	})
	if initial != nil {
		if err := item.writeJSON(initial); err != nil {
			return
		}
	}
	h.broadcastPresence(roomID)
	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-ticker.C:
				item.writeMu.Lock()
				err := connection.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
				item.writeMu.Unlock()
				if err != nil {
					_ = connection.Close()
					return
				}
			}
		}
	}()
	defer close(stop)
	for {
		messageType, body, err := connection.ReadMessage()
		if err != nil {
			return
		}
		if messageType != websocket.TextMessage || len(body) > 16384 {
			continue
		}
		var message struct {
			Type            string                    `json:"type"`
			ListeningMode   string                    `json:"listeningMode"`
			ListeningStatus string                    `json:"listeningStatus"`
			SoloTrack       *domain.NavidromeTrackRef `json:"soloTrack"`
		}
		if json.Unmarshal(body, &message) == nil {
			switch message.Type {
			case "ping":
				_ = item.writeJSON(domain.Event{Type: "pong", RoomID: roomID, ServerTime: time.Now().UTC(), Payload: map[string]any{}})
			case "presence":
				h.SetListeningState(roomID, username, domain.MemberListeningState{
					Mode:      message.ListeningMode,
					Status:    message.ListeningStatus,
					SoloTrack: message.SoloTrack,
				})
			}
		}
	}
}

func (h *Hub) Broadcast(roomID string, event domain.Event) {
	event.RoomID = roomID
	event.ServerTime = time.Now().UTC()
	if h.observer != nil {
		h.observer(roomID, event)
	}
	h.mu.RLock()
	clients := make([]*client, 0, len(h.rooms[roomID]))
	for item := range h.rooms[roomID] {
		clients = append(clients, item)
	}
	h.mu.RUnlock()
	for _, item := range clients {
		if item.connection == nil {
			continue
		}
		if err := item.writeJSON(event); err != nil {
			_ = item.connection.Close()
		}
	}
}

func (h *Hub) OnlineUsers(roomID string) map[string]bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	result := map[string]bool{}
	for item := range h.rooms[roomID] {
		result[item.username] = true
	}
	return result
}

func (h *Hub) OnlineCount(roomID string) int {
	return len(h.OnlineUsers(roomID))
}

func (h *Hub) CloseRoom(roomID string) {
	h.mu.Lock()
	clients := h.rooms[roomID]
	delete(h.rooms, roomID)
	delete(h.listening, roomID)
	if timer := h.emptyTimers[roomID]; timer != nil {
		timer.Stop()
		delete(h.emptyTimers, roomID)
	}
	h.mu.Unlock()
	for item := range clients {
		item.writeMu.Lock()
		_ = item.connection.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, "room closed"), time.Now().Add(2*time.Second))
		_ = item.connection.Close()
		item.writeMu.Unlock()
	}
}

func (h *Hub) KickUser(roomID, username string) {
	h.mu.RLock()
	var targets []*client
	for item := range h.rooms[roomID] {
		if domain.EqualUsername(item.username, username) {
			targets = append(targets, item)
		}
	}
	h.mu.RUnlock()
	for _, item := range targets {
		item.writeMu.Lock()
		_ = item.connection.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "membership removed"), time.Now().Add(2*time.Second))
		_ = item.connection.Close()
		item.writeMu.Unlock()
	}
}

func (h *Hub) KickUserEverywhere(username string) {
	h.mu.RLock()
	rooms := make([]string, 0, len(h.rooms))
	for roomID := range h.rooms {
		rooms = append(rooms, roomID)
	}
	h.mu.RUnlock()
	for _, roomID := range rooms {
		h.KickUser(roomID, username)
	}
}

func (h *Hub) add(roomID string, item *client) {
	h.mu.Lock()
	if timer := h.emptyTimers[roomID]; timer != nil {
		timer.Stop()
		delete(h.emptyTimers, roomID)
	}
	if h.rooms[roomID] == nil {
		h.rooms[roomID] = map[*client]struct{}{}
	}
	h.rooms[roomID][item] = struct{}{}
	h.mu.Unlock()
}

func (h *Hub) remove(roomID string, item *client) {
	h.mu.Lock()
	if clients := h.rooms[roomID]; clients != nil {
		delete(clients, item)
		stillConnected := false
		for remaining := range clients {
			if domain.EqualUsername(remaining.username, item.username) {
				stillConnected = true
				break
			}
		}
		if !stillConnected && h.listening[roomID] != nil {
			delete(h.listening[roomID], strings.ToLower(item.username))
			if len(h.listening[roomID]) == 0 {
				delete(h.listening, roomID)
			}
		}
		if len(clients) == 0 {
			delete(h.rooms, roomID)
			delete(h.listening, roomID)
			var timer *time.Timer
			timer = time.AfterFunc(h.emptyDelay, func() {
				h.mu.Lock()
				if h.emptyTimers[roomID] != timer || len(h.rooms[roomID]) != 0 {
					h.mu.Unlock()
					return
				}
				delete(h.emptyTimers, roomID)
				h.mu.Unlock()
				if h.onEmpty != nil {
					h.onEmpty(context.Background(), roomID)
				}
			})
			h.emptyTimers[roomID] = timer
		}
	}
	h.mu.Unlock()
	h.broadcastPresence(roomID)
}

func sanitizeTrackRef(track *domain.NavidromeTrackRef) *domain.NavidromeTrackRef {
	if track == nil || strings.TrimSpace(track.ID) == "" || strings.TrimSpace(track.Title) == "" {
		return nil
	}
	clip := func(value string, limit int) string {
		value = strings.TrimSpace(value)
		if len(value) <= limit {
			return value
		}
		return value[:limit]
	}
	duration := track.DurationSeconds
	if duration < 0 {
		duration = 0
	}
	return &domain.NavidromeTrackRef{
		ID:              clip(track.ID, 256),
		MusicFolderID:   track.MusicFolderID,
		AlbumID:         clip(track.AlbumID, 256),
		ArtistID:        clip(track.ArtistID, 256),
		Title:           clip(track.Title, 512),
		Artist:          clip(track.Artist, 512),
		Album:           clip(track.Album, 512),
		DurationSeconds: duration,
		CoverArtID:      clip(track.CoverArtID, 256),
	}
}

func normalizeListeningState(state domain.MemberListeningState) domain.MemberListeningState {
	mode := strings.ToLower(strings.TrimSpace(state.Mode))
	if mode != "solo" {
		mode = "together"
	}
	status := strings.ToLower(strings.TrimSpace(state.Status))
	if status != "playing" && status != "paused" {
		status = ""
	}
	var track *domain.NavidromeTrackRef
	if mode == "solo" {
		track = sanitizeTrackRef(state.SoloTrack)
	}
	return domain.MemberListeningState{
		Mode:      mode,
		Status:    status,
		SoloTrack: track,
		UpdatedAt: time.Now().UTC(),
	}
}

func (h *Hub) SetListeningState(roomID, username string, state domain.MemberListeningState) domain.MemberListeningState {
	normalized := normalizeListeningState(state)
	key := strings.ToLower(strings.TrimSpace(username))
	if key != "" {
		h.mu.Lock()
		if h.listening[roomID] == nil {
			h.listening[roomID] = map[string]domain.MemberListeningState{}
		}
		h.listening[roomID][key] = normalized
		h.mu.Unlock()
	}
	h.broadcastPresence(roomID)
	return normalized
}

func (h *Hub) ListeningStates(roomID string) map[string]domain.MemberListeningState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	result := map[string]domain.MemberListeningState{}
	roomListening := h.listening[roomID]
	now := time.Now().UTC()
	copyState := func(entry domain.MemberListeningState) domain.MemberListeningState {
		copied := entry
		if entry.SoloTrack != nil {
			trackCopy := *entry.SoloTrack
			copied.SoloTrack = &trackCopy
		}
		return copied
	}
	for item := range h.rooms[roomID] {
		key := strings.ToLower(item.username)
		if entry, ok := roomListening[key]; ok {
			result[key] = copyState(entry)
		} else {
			result[key] = domain.MemberListeningState{Mode: "together"}
		}
	}
	for key, entry := range roomListening {
		if _, exists := result[key]; !exists && now.Sub(entry.UpdatedAt) <= 90*time.Second {
			result[key] = copyState(entry)
		}
	}
	return result
}

func (h *Hub) BroadcastPresence(roomID string) {
	h.broadcastPresence(roomID)
}

func (h *Hub) broadcastPresence(roomID string) {
	users := h.OnlineUsers(roomID)
	usernames := make([]string, 0, len(users))
	for username := range users {
		usernames = append(usernames, username)
	}
	slices.Sort(usernames)
	h.Broadcast(roomID, domain.Event{
		Type: "presence",
		Payload: map[string]any{
			"onlineUsernames": usernames,
			"onlineCount":     len(usernames),
			"listening":       h.ListeningStates(roomID),
		},
	})
}

func (c *client) writeJSON(value any) error {
	if c.connection == nil {
		return nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.connection.SetWriteDeadline(time.Now().Add(8 * time.Second))
	return c.connection.WriteJSON(value)
}

func (h *Hub) AllRoomsOnlineUsers() map[string][]string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	result := make(map[string][]string, len(h.rooms))
	for roomID, clients := range h.rooms {
		users := []string{}
		seen := map[string]bool{}
		for item := range clients {
			key := strings.ToLower(item.username)
			if !seen[key] {
				users = append(users, item.username)
				seen[key] = true
			}
		}
		slices.Sort(users)
		result[roomID] = users
	}
	return result
}

func (h *Hub) BroadcastUsers(isTarget func(username string) bool, event domain.Event) {
	h.mu.RLock()
	targets := map[*client]string{}
	for roomID, clients := range h.rooms {
		for item := range clients {
			targets[item] = roomID
		}
	}
	h.mu.RUnlock()
	event.ServerTime = time.Now().UTC()
	for item, roomID := range targets {
		if !isTarget(item.username) {
			continue
		}
		event.RoomID = roomID
		if err := item.writeJSON(event); err != nil {
			_ = item.connection.Close()
		}
	}
}
