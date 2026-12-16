package auth

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mythezone/navidrome-music-room/gateway/internal/domain"
)

// GuestShareDescription prefixes the description of every share the gateway
// creates, so startup cleanup only touches its own shares.
const GuestShareDescription = "Music Room guest "

// GuestPlaylistName prefixes each room's guest playlist, followed by the room ID.
const GuestPlaylistName = "Music Room guests "

// MinGuestNavidrome is the oldest Navidrome that refuses a share stream for a
// track no longer in the share, so a guest cannot replay a track that has left
// the guest playlist [SOURCE: server/public/handle_streams.go shareContainsTrack,
// first in v0.64.0].
var MinGuestNavidrome = [3]int{0, 64, 0}

// navidromeAtLeast reports whether a Subsonic serverVersion such as
// "0.65.0 (b2debbb3)" is at least min. An unparsable version, such as a
// source build's "dev", is not.
func navidromeAtLeast(version string, min [3]int) bool {
	core, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(version), "v"), " ")
	core, _, _ = strings.Cut(core, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return false
		}
		if n != min[i] {
			return n > min[i]
		}
	}
	return true
}

// GuestBroker acts in Navidrome as the dedicated non-admin guest account: it
// owns each room's guest playlist and every guest's share of it, and answers
// guest metadata requests. Guests never receive its credentials.
type GuestBroker struct {
	client   *NavidromeClient
	username string
	password string

	mu        sync.Mutex
	folders   []int
	foldersAt time.Time
}

func NewGuestBroker(client *NavidromeClient, username, password string) *GuestBroker {
	return &GuestBroker{client: client, username: strings.TrimSpace(username), password: password}
}

func (b *GuestBroker) Enabled() bool {
	return b != nil && b.username != "" && b.password != ""
}

func (b *GuestBroker) Username() string { return b.username }

func (b *GuestBroker) query() url.Values {
	raw := make([]byte, 6)
	_, _ = rand.Read(raw)
	salt := hex.EncodeToString(raw)
	sum := md5.Sum([]byte(b.password + salt))
	return b.client.authQuery(domain.AuthProof{Username: b.username, Salt: salt, Token: hex.EncodeToString(sum[:])})
}

func (b *GuestBroker) call(ctx context.Context, method string, query url.Values) (map[string]json.RawMessage, error) {
	if !b.Enabled() {
		return nil, domain.NewError(503, "guests_unconfigured", "The gateway has no guest account configured")
	}
	merged := b.query()
	for key, values := range query {
		merged[key] = values
	}
	body, err := b.client.requestBody(ctx, method, merged)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Response map[string]json.RawMessage `json:"subsonic-response"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, domain.NewError(502, "navidrome_bad_response", "Navidrome returned malformed JSON")
	}
	return envelope.Response, nil
}

// Folders returns the guest account's music folders, cached for a minute. It
// refuses an administrator account and a Navidrome older than MinGuestNavidrome.
func (b *GuestBroker) Folders(ctx context.Context) ([]int, error) {
	b.mu.Lock()
	if b.folders != nil && time.Since(b.foldersAt) < time.Minute {
		folders := slices.Clone(b.folders)
		b.mu.Unlock()
		return folders, nil
	}
	b.mu.Unlock()
	query := url.Values{}
	query.Set("username", b.username)
	response, err := b.call(ctx, "getUser", query)
	if err != nil {
		return nil, err
	}
	var version string
	_ = json.Unmarshal(response["serverVersion"], &version)
	if !navidromeAtLeast(version, MinGuestNavidrome) {
		return nil, domain.NewError(503, "guest_navidrome_unsupported", "Guests need Navidrome 0.64.0 or later")
	}
	var user subsonicUser
	if err := json.Unmarshal(response["user"], &user); err != nil {
		return nil, domain.NewError(502, "navidrome_bad_response", "Navidrome returned no guest account")
	}
	if user.AdminRole {
		return nil, domain.NewError(503, "guest_account_admin", "The guest account must not be a Navidrome administrator")
	}
	folders := user.Folder
	if folders == nil {
		folders = []int{}
	}
	b.mu.Lock()
	b.folders, b.foldersAt = slices.Clone(folders), time.Now()
	b.mu.Unlock()
	return folders, nil
}

// GatewayPlaylists lists the guest account's playlists the gateway made.
func (b *GuestBroker) GatewayPlaylists(ctx context.Context) ([]string, error) {
	response, err := b.call(ctx, "getPlaylists", nil)
	if err != nil {
		return nil, err
	}
	var playlists struct {
		Playlist []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Owner string `json:"owner"`
		} `json:"playlist"`
	}
	_ = json.Unmarshal(response["playlists"], &playlists)
	result := make([]string, 0, len(playlists.Playlist))
	for _, playlist := range playlists.Playlist {
		if strings.HasPrefix(playlist.Name, GuestPlaylistName) && domain.EqualUsername(playlist.Owner, b.username) {
			result = append(result, playlist.ID)
		}
	}
	return result, nil
}

// CreatePlaylist creates an empty playlist in the guest account.
func (b *GuestBroker) CreatePlaylist(ctx context.Context, name string) (string, error) {
	query := url.Values{}
	query.Set("name", name)
	response, err := b.call(ctx, "createPlaylist", query)
	if err != nil {
		return "", err
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(response["playlist"], &created); err != nil || created.ID == "" {
		return "", domain.NewError(502, "navidrome_bad_response", "Navidrome did not return the guest playlist")
	}
	return created.ID, nil
}

// SetPlaylist replaces the playlist's tracks.
func (b *GuestBroker) SetPlaylist(ctx context.Context, playlistID string, trackIDs []string) error {
	query := url.Values{}
	query.Set("playlistId", playlistID)
	for _, id := range trackIDs {
		query.Add("songId", id)
	}
	_, err := b.call(ctx, "createPlaylist", query)
	return err
}

func (b *GuestBroker) DeletePlaylist(ctx context.Context, playlistID string) error {
	query := url.Values{}
	query.Set("id", playlistID)
	_, err := b.call(ctx, "deletePlaylist", query)
	return err
}

func (b *GuestBroker) CreateShare(ctx context.Context, playlistID, description string, expires time.Time) (string, error) {
	query := url.Values{}
	query.Set("id", playlistID)
	query.Set("description", description)
	query.Set("expires", strconv.FormatInt(expires.UnixMilli(), 10))
	query.Set("downloadable", "false")
	response, err := b.call(ctx, "createShare", query)
	if err != nil {
		return "", err
	}
	var shares struct {
		Share []struct {
			ID string `json:"id"`
		} `json:"share"`
	}
	if err := json.Unmarshal(response["shares"], &shares); err != nil || len(shares.Share) == 0 || shares.Share[0].ID == "" {
		return "", domain.NewError(502, "navidrome_bad_response", "Navidrome did not return the guest share")
	}
	return shares.Share[0].ID, nil
}

// ExtendShare sets a new expiry. Navidrome's updateShare writes expiry as
// given, so it is always passed.
func (b *GuestBroker) ExtendShare(ctx context.Context, shareID string, expires time.Time) error {
	query := url.Values{}
	query.Set("id", shareID)
	query.Set("expires", strconv.FormatInt(expires.UnixMilli(), 10))
	_, err := b.call(ctx, "updateShare", query)
	return err
}

func (b *GuestBroker) DeleteShare(ctx context.Context, shareID string) error {
	query := url.Values{}
	query.Set("id", shareID)
	_, err := b.call(ctx, "deleteShare", query)
	return err
}

// GatewayShares lists the guest account's shares that this gateway created.
func (b *GuestBroker) GatewayShares(ctx context.Context) ([]string, error) {
	response, err := b.call(ctx, "getShares", nil)
	if err != nil {
		return nil, err
	}
	var shares struct {
		Share []struct {
			ID          string `json:"id"`
			Description string `json:"description"`
		} `json:"share"`
	}
	_ = json.Unmarshal(response["shares"], &shares)
	result := make([]string, 0, len(shares.Share))
	for _, share := range shares.Share {
		if strings.HasPrefix(share.Description, GuestShareDescription) {
			result = append(result, share.ID)
		}
	}
	return result, nil
}

// ShareStreams reads a share's M3U and maps each track ID to its stream token.
// Navidrome signs each token with the share's expiry at the time of reading.
func (b *GuestBroker) ShareStreams(ctx context.Context, shareID string) (map[string]string, error) {
	endpoint := *b.client.baseURL
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/share/" + url.PathEscape(shareID) + "/m3u"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := b.client.client.Do(request)
	if err != nil {
		return nil, domain.NewError(502, "navidrome_unavailable", "Navidrome is unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone {
		return nil, domain.NewError(410, "guest_share_gone", "The guest share no longer exists")
	}
	if response.StatusCode != http.StatusOK {
		return nil, domain.ErrorWithDetails(502, "navidrome_bad_response", "Navidrome returned an unexpected share response", map[string]int{"status": response.StatusCode})
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	return parseShareM3U(body), nil
}

func parseShareM3U(body []byte) map[string]string {
	result := map[string]string{}
	lines := bufio.NewScanner(bytes.NewReader(body))
	lines.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		index := strings.LastIndex(line, "/s/")
		if index < 0 {
			continue
		}
		token := line[index+3:]
		if cut := strings.IndexAny(token, "?#"); cut >= 0 {
			token = token[:cut]
		}
		if id := streamTokenTrackID(token); id != "" {
			result[id] = token
		}
	}
	return result
}

// streamTokenTrackID reads the "id" claim of a share stream token without
// verifying it: Navidrome verifies it on every stream request. [SOURCE]
// navidrome server/public/handle_streams.go, core/auth/claims.go (v0.65.0).
func streamTokenTrackID(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.ID
}

// guestMetadataMethods are the read-only OpenSubsonic calls a guest may make
// through the gateway. Media, artwork, playlists, stars and user data are not.
var guestMetadataMethods = map[string]bool{
	"search3": true, "getRandomSongs": true, "getAlbumList2": true, "getAlbum": true,
	"getArtists": true, "getArtist": true, "getSong": true, "getMusicFolders": true,
}

// guestQueryKeys are the request parameters forwarded for those calls.
var guestQueryKeys = []string{
	"id", "query", "songCount", "songOffset", "albumCount", "albumOffset", "artistCount", "artistOffset",
	"size", "offset", "type", "musicFolderId", "fromYear", "toYear", "genre",
}

// Metadata answers a guest's metadata call as the guest account, which sees
// what Navidrome lets that account see. It returns the raw subsonic-response
// object.
func (b *GuestBroker) Metadata(ctx context.Context, method string, input url.Values) (json.RawMessage, error) {
	if !guestMetadataMethods[method] {
		return nil, domain.NewError(403, "guest_method_forbidden", "Guests cannot make this request")
	}
	query := url.Values{}
	for _, key := range guestQueryKeys {
		if value := strings.TrimSpace(input.Get(key)); value != "" && len(value) <= 256 {
			query.Set(key, value)
		}
	}
	response, err := b.call(ctx, method, query)
	if err != nil {
		return nil, err
	}
	return json.Marshal(response)
}

// ValidateTrack confirms the guest account can see the track.
func (b *GuestBroker) ValidateTrack(ctx context.Context, requested domain.NavidromeTrackRef) (domain.NavidromeTrackRef, error) {
	if strings.TrimSpace(requested.ID) == "" {
		return domain.NavidromeTrackRef{}, domain.NewError(400, "track_invalid", "Track ID is required")
	}
	query := url.Values{}
	query.Set("id", requested.ID)
	response, err := b.call(ctx, "getSong", query)
	if err != nil {
		return domain.NavidromeTrackRef{}, err
	}
	var song subsonicSong
	if err := json.Unmarshal(response["song"], &song); err != nil || song.ID != requested.ID {
		return domain.NavidromeTrackRef{}, domain.NewError(404, "track_not_found", "Track is not available to guests")
	}
	return songRef(song, requested), nil
}
