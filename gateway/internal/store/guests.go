package store

import (
	"context"
	"strings"
	"time"

	"github.com/mythezone/navidrome-music-room/gateway/internal/domain"
)

// isGuestUsername reports whether username is a guest's synthetic username.
// Guests have no member statistics.
func isGuestUsername(username string) bool {
	return strings.HasPrefix(username, domain.GuestUsernamePrefix)
}

// notGuest is an SQL condition excluding guest usernames from column.
func notGuest(column string) string {
	return " AND " + column + " NOT LIKE '" + domain.GuestUsernamePrefix + "%'"
}

// RecordGuest stores who invited a guest, so chat, wishes, queue entries and
// history written under the guest's username stay attributable to the inviter
// after the guest ends.
func (s *Store) RecordGuest(ctx context.Context, guest domain.Guest) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO room_guests(guest_id, room_id, username, display_name, invited_by, joined_unix_ms)
VALUES (?, ?, ?, ?, ?, ?)`, guest.GuestID, guest.RoomID, guest.Username, guest.DisplayName, guest.InvitedBy, unixMillis(guest.CreatedAt))
	return err
}

func (s *Store) RenameGuest(ctx context.Context, guestID, displayName string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE room_guests SET display_name = ? WHERE guest_id = ?", displayName, guestID)
	return err
}

// EndGuests marks guests ended; with no IDs it ends every guest still open,
// since no guest outlives the gateway process.
func (s *Store) EndGuests(ctx context.Context, guestIDs ...string) error {
	now := unixMillis(time.Now().UTC())
	if len(guestIDs) == 0 {
		_, err := s.db.ExecContext(ctx, "UPDATE room_guests SET ended_unix_ms = ? WHERE ended_unix_ms IS NULL", now)
		return err
	}
	for _, id := range guestIDs {
		if _, err := s.db.ExecContext(ctx, "UPDATE room_guests SET ended_unix_ms = ? WHERE guest_id = ? AND ended_unix_ms IS NULL", now, id); err != nil {
			return err
		}
	}
	return nil
}
