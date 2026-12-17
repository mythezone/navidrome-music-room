# Architecture

## Boundaries

The `.ndp` bridge has four Navidrome permissions: `users`, `scheduler`, `http`, and `kvstore`. It receives only explicitly authorized usernames/display names/admin flags, runs a recurring callback, sends to fixed local gateway hosts, and stores a schedule ID plus generation counter. It has no music-folder filesystem permission and no write access.

Navidrome v0.63.2's web application uses React 17, Material UI v4,
react-admin 3, and Vite; plugin configuration is rendered from JSONForms. The
host does not expose a supported sidebar/custom-page or player-control slot.
The plugin therefore publishes the stable `manifest.website` entry
`/music-room/admin/`. A same-origin Compose edge routes that path to a React
17/Material UI v4 console embedded in the gateway binary and routes invitations
below `/music-room/join/{roomID}/` to an embedded Vue 3 room client. No
Navidrome source patch is used.

Both browser surfaces read the `username`, `subsonic-salt`, and
`subsonic-token` values
created by the current Navidrome login and exchanges them for the same
15-minute in-memory gateway session used by MusicMate. It never receives the
user's raw password. The room client owns exactly one audio element and controls
it from the server's revisioned clock. Share QR codes are rendered locally; invite fragments are
not sent to another QR service.

The gateway owns room coordination only. It stores rooms, persistent membership,
invitation digests, queue, playback history, chat, wishes, member counters and badge
selection, security audit records, migration state, and updater state. It does not
persist Navidrome passwords, OpenSubsonic proofs, permanent stream URLs, or audio
bodies.

The Web room and MusicMate own playback. Both use the listener's Navidrome
account for `search3`, `getAlbum`, `getSong`, `getCoverArt`,
`getLyricsBySongId`, and `stream`; MusicMate alone stores a password long-term
in the platform credential store.

## Trust flow

1. The plugin sends its complete allowlist, configured internal/public endpoints, and monotonic generation using a pairing bearer token. The gateway rejects endpoint drift before accepting the lease.
   If the plugin KV state is lost, it consumes the gateway's stale-generation
   response and safely resumes above the stored counter.
2. A new gateway session requires a heartbeat no older than 90 seconds.
3. The gateway forwards an OpenSubsonic salt/token proof only to its configured Navidrome internal URL.
4. `getUser` supplies `adminRole` and accessible folder IDs. The allowlist and Navidrome result must both authorize the user.
5. The opaque gateway session expires after 15 minutes; its OpenSubsonic proof exists only in memory.
6. Every request rechecks the current plugin allowlist. Existing sessions tolerate a stale heartbeat for only 60 additional seconds.

## Playback model

The server stores a base position and optional server-time anchor. A playing client's expected position is:

```text
basePosition + (now - anchorServerTime)
```

Mutations require `expectedRevision`. A stale request receives `409 revision_conflict` with the latest state. The gateway records only `NavidromeTrackRef`; clients independently turn the ID into a media request. When the final WebSocket leaves, a 15-second timer pauses an active room with a new revision.

Queue selection prevents one contributor from monopolizing playback. FIFO chooses the oldest entry from another contributor when possible. Fair-random chooses a contributor first and then one of that contributor's tracks. The personal pending limit is stored per room.

Owners and Navidrome administrators control shared play/pause/seek and `previous`.
`next` also accepts any member when `allowMemberSkip` is enabled (the default), or
the contributor of the current track when it is disabled. Contributor permission
is tied to the same playback revision checked by the mutation. Snapshots expose
`canControl`, `canSkip`, `canReorderQueue`, and `canFulfillWish` separately. Member
play/pause otherwise remains local to that browser.

Managers can reorder, pin, and shuffle the pending queue; shuffle preserves the
first pending entry. History supports bounded `limit`/`offset` pagination and
re-queue through the usual track-access and queue-limit checks. Browser audio
still streams directly from Navidrome, including the optional five-band Web Audio
EQ; mobile devices bypass the EQ graph for native background playback.

## Community and localization

The Web room and Admin Console share seven supported locales (`en`, `zh-CN`,
`zh-TW`, `ja`, `es`, `fr`, `de`). Detection prefers the saved `nmr:locale`, then
Navidrome's `i18nextLng`/`locale`, then browser languages, falling back to English.
Clients translate stable API error codes and retain language choices locally.

Chat is room-scoped and delivered through WebSocket events with paginated REST
history. Messages support member mentions, validated library references, reviews,
reply previews, and two localized built-in sticker packs. Senders can recall
within five minutes; managers can delete messages. Recall/deletion leaves a
tombstone and clears message content, including reply previews of that content.
Wishes describe tracks, albums, or artists; managers fulfill them with response
notes and resource links.

Statistics and leaderboards derive from playback history, chat, and audit records
for UTC calendar periods `day`, `week` (Monday start), `month`, `year`, or `all`.
The listening clock groups activity by UTC hour. `member_stats` holds accumulated
room presence, requested/listened/chat counts, and the selected badge. Presence is
counted once per connected username per room, even with multiple sockets. Ten
levels combine presence minutes and participation counters; badges and unlock
times are derived from those counters and supporting history/audit records.

## Guests

Guests are opt-in per room and require a gateway guest account
(`MUSIC_ROOM_GUEST_USERNAME`/`MUSIC_ROOM_GUEST_PASSWORD`, a non-admin Navidrome user
outside the plugin allowlist). Each member has a guest link, `/join/guest/{code}`,
separate from the members-only room link. The code is ten base62 characters of an HMAC
of the room, the member and the room's `guest_link_epoch`, keyed by
`secrets/guest-link-key` in the data directory. `guest_links` maps each code's SHA-256
to its room, member and epoch, so the link can redirect to the room with the code as
`#guest=`. Signed-in visitors ignore the code; a visitor
with no login redeems it at `/guests/redeem`, which creates an in-memory guest bound to
that member. Ending all guests or turning guests off bumps the epoch, which changes
every member's token. Guest sessions live only in memory; `room_guests` keeps a record
of each guest (synthetic username, name, inviter, joined and ended times), so chat,
wishes, queue entries and history written under a guest's username stay attributable
to the inviter. A gateway restart ends every guest and deletes the shares and playlists
it finds from an earlier run.

Media: the gateway keeps one playlist per room while it has guests, owned by the guest account, holding
the previous track, the current track and the pending queue. Each guest gets a
Navidrome share of it. Queue and playback broadcasts mark the room for a playlist
sync; when its tracks change the gateway sends `guest_media`, and guests fetch fresh
share stream URLs from `/rooms/{id}/guest/media`. Navidrome resolves a playlist share's
tracks on every stream request, so a track dropped from the playlist stops streaming.
Metadata: guests call `/rooms/{id}/guest/subsonic/{method}`, which forwards a fixed set
of read-only OpenSubsonic methods as the guest account.

Liveness: every five seconds the gateway checks each inviter. An inviter is live while
the room plays and their room page is connected, in any listening mode. After the
room's `guestIdleMinutes` without that, the inviter's guests end. Guests never skip,
and they have no member statistics, rankings entry or profile.

Navidrome behaviour guests rely on, read from `navidrome/navidrome` source at v0.64.0 and
v0.65.0 on 2026-12-17 rather than a documented API. Guests need Navidrome 0.64.0 or later,
the first that refuses a stream for a track no longer in the share; on an older Navidrome
the gateway refuses guests with `guest_navidrome_unsupported`. Re-check the table when that
minimum moves:

| relied on | where |
|---|---|
| A stream request reloads the share, refuses it once expired, and refuses a track not in the share or a library the owner cannot read | `server/public/handle_streams.go` `handleStream`, `shareContainsTrack` |
| A playlist share resolves its tracks from the playlist on every load, so playlist edits show through | `persistence/share_repository.go` `loadMedia` |
| A stream token's expiry is the share's expiry when the M3U was served; the M3U is public | `server/public/handle_shares.go` `handleM3U` |
| `updateShare` can change the expiry but not the contents | `core/share.go` |
| `getShares` lists only the caller's shares, except for an administrator | `persistence/share_repository.go` `selectShare` |
| `createPlaylist` with `playlistId` and `songId`s replaces the playlist's tracks | `server/subsonic/playlists.go` |
| `getUser` returns `adminRole` and the user's `folder` list | `server/subsonic/users.go` |

The gateway reads a stream token's `id` claim without verifying it, only to map tracks to
URLs; Navidrome verifies the token on every stream request.

## Persistence

SQLite lives below the plugin folder but does not share Navidrome's schema. WAL, foreign keys, one writer lock for compound mutations, and transactional migrations are enabled. Current tables are:

- `rooms`
- `members`
- `invites`
- `queue`
- `playback_history`
- `chat_messages`
- `room_wishes`
- `member_stats`
- `security_audit`
- `guest_links`
- `room_guests`
- `plugin_state`
- `update_state`
- `schema_migrations`

Migration v5 adds `rooms.allow_member_skip` (default `1`) and the three community
tables. Migration v6 adds `rooms.guests_enabled` (default `0`),
`rooms.guest_idle_minutes` (default `10`), `rooms.guest_link_epoch` (default `0`) and
the two guest tables. Statistics, rankings, levels, and achievements are computed from the
stored records rather than duplicated in separate tables.

## Deployment model

The Compose edge is the only published listener. It forwards `/` to Navidrome
and strips `/music-room/` before forwarding HTTP and WebSocket traffic to the
private gateway listener. Consequently Navidrome login storage is same-origin
with the management console, and a single TLS certificate protects both.
The edge access-log format intentionally omits query strings because
OpenSubsonic proofs are query parameters.

v1.2 supports one gateway process. The launcher supervises that process and owns
atomic signed-release switching and database rollback. The Admin Web UI coordinates
Navidrome rescan/re-enable over the shared origin. Scheduled release checks send
admin-only WebSocket notices, optional webhooks, and plugin-sync metadata for
Navidrome heartbeat logs; see [UPDATES.md](UPDATES.md). Redis, distributed locks,
cloud relays, and multi-node consensus are intentionally absent.
