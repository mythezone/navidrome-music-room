package domain

import "time"

const (
	RoomOpen   = "open"
	RoomClosed = "closed"

	PlaybackStopped = "stopped"
	PlaybackPlaying = "playing"
	PlaybackPaused  = "paused"

	RoleGuest = "guest"

	QueueFIFO       = "fifo"
	QueueFairRandom = "fair_random"
)

type User struct {
	Username       string `json:"username"`
	DisplayName    string `json:"displayName"`
	Admin          bool   `json:"adminRole"`
	MusicFolderIDs []int  `json:"musicFolderIDs"`
}

type AuthProof struct {
	Username string
	Salt     string
	Token    string
}

type Session struct {
	ID   string
	User User
	// Guest is set for an anonymous guest session; User then carries the
	// guest's synthetic username and the library scope it may search.
	Guest      *Guest
	Proof      AuthProof
	Generation int64
	CreatedAt  time.Time
	ExpiresAt  time.Time
}

type AuthExchange struct {
	SessionToken       string    `json:"sessionToken"`
	ExpiresAt          time.Time `json:"expiresAt"`
	User               User      `json:"user"`
	NavidromeBaseURL   string    `json:"navidromeBaseURL"`
	GatewayBaseURL     string    `json:"gatewayBaseURL"`
	PluginLeaseExpires time.Time `json:"pluginLeaseExpiresAt"`
}

type RoomCapabilities struct {
	Chat          bool `json:"chat"`
	Stickers      bool `json:"stickers"`
	Statistics    bool `json:"statistics"`
	Rankings      bool `json:"rankings"`
	Achievements  bool `json:"achievements"`
	Uploads       bool `json:"uploads"`
	OnlineSources bool `json:"onlineSources"`
	Invites       bool `json:"invites"`
	Queue         bool `json:"queue"`
	History       bool `json:"history"`
}

func FreeCapabilities() RoomCapabilities {
	return RoomCapabilities{Chat: true, Stickers: true, Statistics: true, Rankings: true, Achievements: true, Invites: true, Queue: true, History: true, Uploads: false, OnlineSources: false}
}

type Room struct {
	AllowMemberSkip  bool   `json:"allowMemberSkip"`
	RoomID           string `json:"roomID"`
	Name             string `json:"name"`
	OwnerUsername    string `json:"ownerUsername"`
	OwnerDisplayName string `json:"ownerDisplayName"`
	Status           string `json:"status"`
	QueueLimit       int    `json:"queueLimit"`
	PlaybackMode     string `json:"playbackMode"`
	MusicFolderIDs   []int  `json:"musicFolderIDs"`
	PreloadNextTrack bool   `json:"preloadNextTrack"`
	GuestsEnabled    bool   `json:"guestsEnabled"`
	GuestIdleMinutes int    `json:"guestIdleMinutes"`
	// GuestLinkEpoch is mixed into every member's guest link; bumping it
	// invalidates them all.
	GuestLinkEpoch int64            `json:"-"`
	Capabilities   RoomCapabilities `json:"capabilities"`
	OnlineCount    int              `json:"onlineCount"`
	CreatedAt      time.Time        `json:"createdAt"`
	UpdatedAt      time.Time        `json:"updatedAt"`
}

type Member struct {
	RoomID          string             `json:"roomID,omitempty"`
	Username        string             `json:"username"`
	DisplayName     string             `json:"displayName"`
	Role            string             `json:"role"`
	Active          bool               `json:"active"`
	Online          bool               `json:"online"`
	ListeningMode   string             `json:"listeningMode,omitempty"`
	ListeningStatus string             `json:"listeningStatus,omitempty"`
	SoloTrack       *NavidromeTrackRef `json:"soloTrack,omitempty"`
	GuestID         string             `json:"guestID,omitempty"`
	InvitedBy       string             `json:"invitedBy,omitempty"`
	InvitedByName   string             `json:"invitedByName,omitempty"`
	JoinedAt        time.Time          `json:"joinedAt"`
	LastSeenAt      time.Time          `json:"lastSeenAt"`
}

type MemberListeningState struct {
	Mode      string             `json:"mode"`
	Status    string             `json:"status,omitempty"`
	SoloTrack *NavidromeTrackRef `json:"soloTrack,omitempty"`
	UpdatedAt time.Time          `json:"updatedAt"`
}

type Invite struct {
	InviteID  string     `json:"inviteID"`
	RoomID    string     `json:"roomID"`
	Label     string     `json:"label"`
	ExpiresAt time.Time  `json:"expiresAt"`
	MaxUses   int        `json:"maxUses"`
	UseCount  int        `json:"useCount"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	Invite    string     `json:"invite,omitempty"`
	ShareURL  string     `json:"shareURL,omitempty"`
	DeepLink  string     `json:"deepLink,omitempty"`
}

type NavidromeTrackRef struct {
	ID              string  `json:"id"`
	MusicFolderID   int     `json:"musicFolderID"`
	AlbumID         string  `json:"albumID,omitempty"`
	ArtistID        string  `json:"artistID,omitempty"`
	Title           string  `json:"title"`
	Artist          string  `json:"artist"`
	Album           string  `json:"album"`
	DurationSeconds float64 `json:"durationSeconds"`
	CoverArtID      string  `json:"coverArtID,omitempty"`
}

type QueueEntry struct {
	QueueID         string            `json:"queueID"`
	RoomID          string            `json:"roomID,omitempty"`
	Position        int               `json:"position"`
	Track           NavidromeTrackRef `json:"track"`
	Contributor     string            `json:"contributorUsername"`
	ContributorName string            `json:"contributorDisplayName"`
	CreatedAt       time.Time         `json:"createdAt"`
}

type PlaybackState struct {
	Revision         int64              `json:"revision"`
	ServerTime       time.Time          `json:"serverTime"`
	Status           string             `json:"status"`
	PausedForEmpty   bool               `json:"pausedForEmpty"`
	PositionSeconds  float64            `json:"positionSeconds"`
	AnchorServerTime *time.Time         `json:"anchorServerTime,omitempty"`
	CurrentTrack     *NavidromeTrackRef `json:"currentTrack,omitempty"`
	NextTrack        *NavidromeTrackRef `json:"nextTrack,omitempty"`
	Contributor      string             `json:"contributorUsername,omitempty"`
	ContributorName  string             `json:"contributorDisplayName,omitempty"`
}

type HistoryEntry struct {
	HistoryID       string            `json:"historyID"`
	RoomID          string            `json:"roomID,omitempty"`
	Track           NavidromeTrackRef `json:"track"`
	Contributor     string            `json:"contributorUsername"`
	ContributorName string            `json:"contributorDisplayName"`
	StartedAt       time.Time         `json:"startedAt"`
	FinishedAt      *time.Time        `json:"finishedAt,omitempty"`
	PlayedSeconds   float64           `json:"playedSeconds"`
}

type Snapshot struct {
	Permissions  RoomPermissions `json:"permissions"`
	UpdateNotice *UpdateNotice   `json:"updateNotice,omitempty"`
	Room         Room            `json:"room"`
	Self         Member          `json:"self"`
	Members      []Member        `json:"members"`
	Queue        []QueueEntry    `json:"queue"`
	Playback     PlaybackState   `json:"playback"`
	History      []HistoryEntry  `json:"history"`
	GeneratedAt  time.Time       `json:"generatedAt"`
}

type PluginUser struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Admin       bool   `json:"admin"`
}

type PluginSync struct {
	PluginVersion        string       `json:"pluginVersion"`
	Generation           int64        `json:"generation"`
	NavidromeInternalURL string       `json:"navidromeInternalURL"`
	NavidromePublicURL   string       `json:"navidromePublicURL"`
	GatewayPublicURL     string       `json:"gatewayPublicURL"`
	LicenseFile          string       `json:"licenseFile,omitempty"`
	UpdateChannel        string       `json:"updateChannel,omitempty"`
	Users                []PluginUser `json:"users"`
	SentAt               time.Time    `json:"sentAt"`
}

type PluginState struct {
	PluginVersion      string       `json:"pluginVersion"`
	Generation         int64        `json:"generation"`
	NavidromePublicURL string       `json:"navidromePublicURL"`
	GatewayPublicURL   string       `json:"gatewayPublicURL"`
	LicenseFile        string       `json:"licenseFile,omitempty"`
	UpdateChannel      string       `json:"updateChannel,omitempty"`
	Users              []PluginUser `json:"users"`
	LastHeartbeat      time.Time    `json:"lastHeartbeat"`
}

func (p PluginState) User(username string) (PluginUser, bool) {
	for _, user := range p.Users {
		if EqualUsername(user.Username, username) {
			return user, true
		}
	}
	return PluginUser{}, false
}

type Event struct {
	Type       string    `json:"type"`
	RoomID     string    `json:"roomID"`
	Revision   int64     `json:"revision,omitempty"`
	ServerTime time.Time `json:"serverTime"`
	Payload    any       `json:"payload"`
}

type RoomPermissions struct {
	CanManage       bool `json:"canManage"`
	CanControl      bool `json:"canControl"`
	CanSkip         bool `json:"canSkip"`
	CanReorderQueue bool `json:"canReorderQueue"`
	CanFulfillWish  bool `json:"canFulfillWish"`
}

// Guest is an anonymous room listener bound to the member who invited them.
// Live guests are held only in gateway memory; room_guests keeps their record.
type Guest struct {
	GuestID       string    `json:"guestID"`
	RoomID        string    `json:"roomID"`
	Username      string    `json:"username"`
	DisplayName   string    `json:"displayName"`
	InvitedBy     string    `json:"invitedBy"`
	InvitedByName string    `json:"invitedByName"`
	ShareID       string    `json:"-"`
	CreatedAt     time.Time `json:"createdAt"`
}

// GuestUsernamePrefix starts every synthetic guest username. The rest is a
// random 128-bit guest ID, so it never matches a member's username.
const GuestUsernamePrefix = "guest:"

type UpdateNotice struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	Channel        string `json:"channel"`
	ReleaseURL     string `json:"releaseURL,omitempty"`
}
