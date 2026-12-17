package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type KillLeaderboardEntry struct {
	UserID string
	Kills  int64
}

// StartKillLeaderboardSetup creates or resumes the historical scan. A ready
// leaderboard is left untouched so running /klbsetup twice cannot reset data.
func (d *DB) StartKillLeaderboardSetup(guildID string) (bool, error) {
	if guildID == "" {
		return false, fmt.Errorf("guild ID is required")
	}

	tx, err := d.conn.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var status string
	err = tx.QueryRow(`SELECT status FROM kill_leaderboard_setup WHERE guild_id = ?`, guildID).Scan(&status)
	switch {
	case err == nil && status == "ready":
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return false, nil
	case err == nil:
		_, err = tx.Exec(`UPDATE kill_leaderboard_setup SET status = 'scanning', started_at = ?, completed_at = NULL WHERE guild_id = ?`, time.Now().Unix(), guildID)
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.Exec(`INSERT INTO kill_leaderboard_setup (guild_id, status, started_at) VALUES (?, 'scanning', ?)`, guildID, time.Now().Unix())
	}
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// KillLeaderboardSetupStatus returns "scanning", "ready", or an empty string
// when this guild has not initialized its leaderboard.
func (d *DB) KillLeaderboardSetupStatus(guildID string) (string, error) {
	var status string
	err := d.conn.QueryRow(`SELECT status FROM kill_leaderboard_setup WHERE guild_id = ?`, guildID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return status, err
}

// RecordKillLeaderboardEvent stores one confirmed kill. It is deliberately a
// no-op before setup begins, and the source message key makes retries and
// historical rescans idempotent.
func (d *DB) RecordKillLeaderboardEvent(guildID, sourceMessageID, confirmationMessageID, userID string, at time.Time) (bool, error) {
	if guildID == "" || sourceMessageID == "" || confirmationMessageID == "" || userID == "" {
		return false, fmt.Errorf("guild, source message, confirmation message, and user IDs are required")
	}
	result, err := d.conn.Exec(`INSERT OR IGNORE INTO kill_leaderboard_events
		(guild_id, source_message_id, confirmation_message_id, user_id, created_at)
		SELECT ?, ?, ?, ?, ?
		WHERE EXISTS (SELECT 1 FROM kill_leaderboard_setup WHERE guild_id = ?)`,
		guildID, sourceMessageID, confirmationMessageID, userID, at.Unix(), guildID)
	if err != nil {
		return false, err
	}
	inserted, err := result.RowsAffected()
	return inserted == 1, err
}

// CompleteKillLeaderboardSetup marks the historical scan as complete.
func (d *DB) CompleteKillLeaderboardSetup(guildID string) error {
	result, err := d.conn.Exec(`UPDATE kill_leaderboard_setup
		SET status = 'ready', completed_at = ?
		WHERE guild_id = ?`, time.Now().Unix(), guildID)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated == 0 {
		return fmt.Errorf("kill leaderboard setup was not started for guild %s", guildID)
	}
	return nil
}

// KillLeaderboard returns the top users by confirmed kill count.
func (d *DB) KillLeaderboard(guildID string, limit int) ([]KillLeaderboardEntry, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := d.conn.Query(`SELECT user_id, COUNT(*) AS kills
		FROM kill_leaderboard_events
		WHERE guild_id = ?
		GROUP BY user_id
		ORDER BY kills DESC, user_id
		LIMIT ?`, guildID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []KillLeaderboardEntry
	for rows.Next() {
		var entry KillLeaderboardEntry
		if err := rows.Scan(&entry.UserID, &entry.Kills); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}
