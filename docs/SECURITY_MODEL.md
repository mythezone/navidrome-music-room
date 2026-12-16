# Security model

## Protected assets

- Navidrome credentials and OpenSubsonic proofs
- library ACLs and media availability
- room membership and invitation secrets
- authoritative playback/queue state
- updater and plugin pairing keys
- room database and backups

## Primary threats and controls

| Threat | Control |
|---|---|
| Anonymous or removed user joins | Members: Navidrome proof + current plugin allowlist on every session use. Guests (opt-in per room): a per-member 10-character guest code (about 59 bits, from an HMAC keyed by a gateway secret; lookups share the invitation rate limit), bound to that member, who must stay allowlisted, an active member, and in the room while it plays; ended on removal, the room kill switch or turning guests off (both also change every token), or gateway restart |
| Guest reaches the library | A guest's media is a Navidrome share of the room's guest playlist (previous, current and pending tracks), owned by a dedicated non-admin account; Navidrome rechecks the share on every stream request. Metadata calls are an allowlist of read-only methods, made as that account, so a guest can read whatever it can read, and add it to the queue to hear it. The gateway refuses an administrator guest account, and so never lists other users' shares, and refuses guests on Navidrome older than 0.64.0, which streams a track after it has left the share. Each guest has the same personal queue limit as a member. Guests never skip |
| Guest pollutes member data | Guests never write member statistics and are filtered from rankings; they have no profile. `room_guests` records each guest's inviter, so what a guest posted stays attributable after they end |
| Leftover guest shares or playlists | Each guest's share is deleted when the guest ends; a room's guest playlist when its last guest has gone; any left from an earlier run at startup. Shares expire after 24 hours regardless |
| Client chooses an internal upstream (SSRF) | Gateway has one configured Navidrome URL; client URLs are ignored |
| Invitation leaks into logs | HTTPS link stores secret after `#`; gateway stores only SHA-256 |
| Long-lived token in WebSocket URL | One-use 60-second ticket bound to room and session |
| Member takes over playback | Server-side manager check; optimistic revision check |
| Room grants broader music access | Join and queue folder checks; every client streams with its own account |
| Audio proxy becomes data exfiltration path | Gateway implements no media endpoint; guests stream from Navidrome share URLs |
| Stale or disabled plugin leaves service open | 90-second lease for new work, 60-second existing-session grace |
| Malicious update | Fixed GitHub repository, HTTPS host allowlist, SHA-256, pinned TUF-authenticated Sigstore root, network-independent signature verification, safe extraction, health rollback |
| Archive traversal or device file | Clean relative paths; regular files/directories only; extraction size limit |
| Database migration failure | Consistent pre-migration and pre-switch backups; launcher restore |
| Secrets in diagnostics | Structured logs omit URL query and authorization; the admin-only opt-in export contains aggregate health and excludes URLs, names, identifiers, invitation data, credentials, and database rows |

## Deployment requirements

- Terminate TLS at a trusted reverse proxy.
- Keep the internal gateway and Navidrome addresses off the public network.
- Use a random pairing token of at least 32 characters and private file permissions.
- Do not enable `MUSIC_ROOM_TRUST_PROXY` unless requests arrive only through your proxy.
- Configure a strict origin allowlist for browser-based clients.
- Run Navidrome and the gateway as the same non-root UID only when sharing a plugin bind mount.
- Back up `room-data` and test restore before production upgrades.

## Known v1 limitations

- Guests can search, add and so hear anything the guest account can read, including libraries the room does not use. Give that account only the libraries guests may hear.
- Guest links are for people the member trusts. A link has no expiry or use limit, and anyone it is passed on to can use it. Anyone holding it can join as their guest while the member stays in the room; a guest who joins while the member is away is ended after the room's idle time. Ending all guests or turning guests off is the way to retire every link.
- A guest share's stream token is signed by Navidrome and valid until the share is deleted or expires (24 hours, renewed while the guest stays). A guest who copies a stream URL can replay that track until then.
- One guest account per gateway. Two gateways sharing one account delete each other's guest shares and playlists at startup.
- Guest records (chosen name, inviter, join and end times) stay in the room database until the room is deleted.

- In-memory sessions and presence prevent horizontal gateway scaling.
- The private Navidrome rescan/enable API is version-sensitive.
- The gateway validates `getSong` access, but Navidrome's returned song model does not carry a music-folder ID; the client-provided folder is checked against both the room and `getUser` ACL list.
- A compromised client can publish misleading track metadata only until the gateway normalizes it with `getSong`; it cannot obtain media it cannot access.
