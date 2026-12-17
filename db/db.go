package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type DB struct {
	conn *sql.DB
}

func Open(path string) (*DB, error) {
	// Every pooled connection gets these settings. The busy timeout makes
	// concurrent writers wait instead of failing with SQLITE_BUSY, and
	// immediate transactions take the write lock up front so a read-then-write
	// transaction cannot fail when it upgrades its lock.
	conn, err := sql.Open("sqlite", path+"?_busy_timeout=10000&_journal_mode=WAL&_foreign_keys=1&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("opening database: %w", err)
	}

	d := &DB{conn: conn}
	if err := d.migrate(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("running migrations: %w", err)
	}

	return d, nil
}

func (d *DB) Close() error {
	return d.conn.Close()
}

func (d *DB) migrate() error {
	migrations := []string{
		`CREATE TABLE IF NOT EXISTS notes (
			name       TEXT PRIMARY KEY,
			short_desc TEXT NOT NULL DEFAULT '',
			content    TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS admins (
			platform   TEXT NOT NULL,
			user_id    TEXT NOT NULL,
			added_by   TEXT NOT NULL,
			PRIMARY KEY (platform, user_id)
		)`,
		`CREATE TABLE IF NOT EXISTS timed_bans (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			platform   TEXT NOT NULL,
			chat_id    TEXT NOT NULL,
			user_id    TEXT NOT NULL,
			expires_at INTEGER NOT NULL,
			reason     TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS warnings (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			platform    TEXT NOT NULL,
			user_id     TEXT NOT NULL,
			reason      TEXT,
			warned_by   TEXT NOT NULL,
			timestamp   INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS mod_actions (
			id             INTEGER PRIMARY KEY AUTOINCREMENT,
			platform       TEXT NOT NULL,
			moderator_id   TEXT NOT NULL,
			target_id      TEXT NOT NULL,
			action         TEXT NOT NULL,
			reason         TEXT,
			timestamp      INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS discord_kills ON mod_actions(moderator_id, target_id)
			WHERE platform = 'discord' AND action = 'kill'`,
		`CREATE TABLE IF NOT EXISTS cases (
			id             INTEGER PRIMARY KEY AUTOINCREMENT,
			case_number    INTEGER NOT NULL UNIQUE,
			action_type    TEXT NOT NULL,
			platform       TEXT NOT NULL,
			target_id      TEXT NOT NULL,
			moderator_id   TEXT NOT NULL,
			reason         TEXT,
			timestamp      INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS excluded_channels (
			guild_id       TEXT NOT NULL,
			channel_id     TEXT NOT NULL,
			PRIMARY KEY (guild_id, channel_id)
		)`,
		`CREATE TABLE IF NOT EXISTS nickname_approvals (
			guild_id TEXT NOT NULL,
			user_id  TEXT NOT NULL,
			PRIMARY KEY (guild_id, user_id)
		)`,
		`CREATE TABLE IF NOT EXISTS mutes (
			id             INTEGER PRIMARY KEY AUTOINCREMENT,
			platform       TEXT NOT NULL,
			chat_id        TEXT NOT NULL,
			user_id        TEXT NOT NULL,
			expires_at     INTEGER NOT NULL,
			reason         TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS starboard (
			id              INTEGER PRIMARY KEY AUTOINCREMENT,
			original_msg_id TEXT NOT NULL UNIQUE,
			starboard_msg_id TEXT,
			channel_id      TEXT NOT NULL,
			guild_id        TEXT NOT NULL,
			author_id       TEXT NOT NULL,
			content         TEXT,
			star_count      INTEGER NOT NULL DEFAULT 0,
			timestamp       INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS sobboard (
			id              INTEGER PRIMARY KEY AUTOINCREMENT,
			original_msg_id TEXT NOT NULL UNIQUE,
			starboard_msg_id TEXT,
			channel_id      TEXT NOT NULL,
			guild_id        TEXT NOT NULL,
			author_id       TEXT NOT NULL,
			content         TEXT,
			star_count      INTEGER NOT NULL DEFAULT 0,
			timestamp       INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS garmin_context_cutoffs (
			channel_id TEXT PRIMARY KEY,
			message_id TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS gsmarena_cache (
			cache_key  TEXT PRIMARY KEY,
			body       BLOB NOT NULL,
			fetched_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS kudos (
			user_id    TEXT PRIMARY KEY,
			balance    INTEGER NOT NULL DEFAULT 0 CHECK (balance >= 0),
			last_daily INTEGER NOT NULL DEFAULT 0,
			streak     INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS reminders (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id    TEXT NOT NULL,
			channel_id TEXT NOT NULL,
			due_at     INTEGER NOT NULL,
			content    TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS kud_escrow (
			game_id TEXT NOT NULL, game TEXT NOT NULL, user_id TEXT NOT NULL,
			stake INTEGER NOT NULL CHECK(stake > 0), PRIMARY KEY(game_id, user_id)
		)`,
		`CREATE TABLE IF NOT EXISTS kud_stats (
			user_id TEXT PRIMARY KEY, played INTEGER NOT NULL DEFAULT 0,
			wins INTEGER NOT NULL DEFAULT 0, draws INTEGER NOT NULL DEFAULT 0,
			wagered INTEGER NOT NULL DEFAULT 0, paid INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS kud_drain_seen (user_id TEXT PRIMARY KEY, played INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS kud_loans (
			borrower TEXT PRIMARY KEY, lender TEXT NOT NULL,
			principal INTEGER NOT NULL CHECK(principal > 0),
			remaining INTEGER NOT NULL CHECK(remaining > 0), carry INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS kud_upgrades (
			user_id TEXT NOT NULL, upgrade TEXT NOT NULL, level INTEGER NOT NULL CHECK(level >= 0),
			PRIMARY KEY(user_id, upgrade)
		)`,
		`CREATE TABLE IF NOT EXISTS cookies (
			user_id TEXT PRIMARY KEY, received INTEGER NOT NULL DEFAULT 0, last_given INTEGER NOT NULL DEFAULT 0
		)`,
		`DROP TABLE IF EXISTS garmin_memory_consent`,
		`DROP TABLE IF EXISTS garmin_user_memory`,
	}

	for _, m := range migrations {
		if _, err := d.conn.Exec(m); err != nil {
			return fmt.Errorf("executing migration: %w", err)
		}
	}
	var hasNoteDescription int
	if err := d.conn.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('notes') WHERE name = 'short_desc'`).Scan(&hasNoteDescription); err != nil {
		return fmt.Errorf("checking notes schema: %w", err)
	}
	if hasNoteDescription == 0 {
		if _, err := d.conn.Exec(`ALTER TABLE notes ADD COLUMN short_desc TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("adding note descriptions: %w", err)
		}
	}

	var hasKudosStreak int
	if err := d.conn.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('kudos') WHERE name = 'streak'`).Scan(&hasKudosStreak); err != nil {
		return fmt.Errorf("checking kudos schema: %w", err)
	}
	if hasKudosStreak == 0 {
		if _, err := d.conn.Exec(`ALTER TABLE kudos ADD COLUMN streak INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("adding kudos streak: %w", err)
		}
	}
	if err := d.migrateNoteMarkup(); err != nil {
		return err
	}
	if err := d.migrateV14Notes(); err != nil {
		return err
	}
	return d.migrateSettings()
}

// --- GSMArena cache ---

func (d *DB) GetGSMArenaCache(key string, ttl time.Duration) ([]byte, bool, error) {
	var body []byte
	var fetchedAt int64
	err := d.conn.QueryRow("SELECT body, fetched_at FROM gsmarena_cache WHERE cache_key = ?", key).Scan(&body, &fetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if time.Since(time.Unix(fetchedAt, 0)) >= ttl {
		_, _ = d.conn.Exec("DELETE FROM gsmarena_cache WHERE cache_key = ?", key)
		return nil, false, nil
	}
	return body, true, nil
}

func (d *DB) SetGSMArenaCache(key string, body []byte) error {
	_, err := d.conn.Exec(`INSERT INTO gsmarena_cache (cache_key, body, fetched_at) VALUES (?, ?, ?)
		ON CONFLICT(cache_key) DO UPDATE SET body = excluded.body, fetched_at = excluded.fetched_at`, key, body, time.Now().Unix())
	return err
}

// --- Notes ---

func (d *DB) GetNote(name string) (string, error) {
	content, _, err := d.GetNoteForDelivery(name)
	return content, err
}

// GetNoteForDelivery distinguishes preserved legacy Markdown from authored markup.
func (d *DB) GetNoteForDelivery(name string) (string, bool, error) {
	var content string
	var markupEnabled bool
	err := d.conn.QueryRow("SELECT content, markup_enabled FROM notes WHERE name = ?", name).Scan(&content, &markupEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return content, markupEnabled, err
}

type NoteSummary struct {
	Name      string `json:"name"`
	ShortDesc string `json:"short_desc"`
}

func (d *DB) ListNotes() ([]NoteSummary, error) {
	rows, err := d.conn.Query("SELECT name, short_desc FROM notes ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var notes []NoteSummary
	for rows.Next() {
		var note NoteSummary
		if err := rows.Scan(&note.Name, &note.ShortDesc); err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	return notes, rows.Err()
}

func (d *DB) AddNote(name, shortDesc, content string) error {
	_, err := d.conn.Exec("INSERT INTO notes (name, short_desc, content) VALUES (?, ?, ?)", name, shortDesc, content)
	return err
}

func (d *DB) EditNote(name, shortDesc, content string) error {
	res, err := d.conn.Exec("UPDATE notes SET short_desc = ?, content = ?, markup_enabled = 1 WHERE name = ?", shortDesc, content, name)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("note %q not found", name)
	}
	return nil
}

func (d *DB) RenameNote(oldName, newName string) error {
	res, err := d.conn.Exec("UPDATE notes SET name = ? WHERE name = ?", newName, oldName)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("note %q not found", oldName)
	}
	return nil
}

func (d *DB) DeleteNote(name string) error {
	res, err := d.conn.Exec("DELETE FROM notes WHERE name = ?", name)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("note %q not found", name)
	}
	return nil
}

// Legacy admin rows are retained for migration; authorization never reads them.

func (d *DB) AddAdmin(platform, userID, addedBy string) error {
	_, err := d.conn.Exec("INSERT OR IGNORE INTO admins (platform, user_id, added_by) VALUES (?, ?, ?)", platform, userID, addedBy)
	return err
}

func (d *DB) RemoveAdmin(platform, userID string) error {
	_, err := d.conn.Exec("DELETE FROM admins WHERE platform = ? AND user_id = ?", platform, userID)
	return err
}

// --- Timed Bans ---

type TimedBan struct {
	ID        int64
	Platform  string
	ChatID    string
	UserID    string
	ExpiresAt int64
	Reason    string
}

func (d *DB) AddTimedBan(platform, chatID, userID string, expiresAt int64, reason string) (int64, error) {
	res, err := d.conn.Exec(
		"INSERT INTO timed_bans (platform, chat_id, user_id, expires_at, reason) VALUES (?, ?, ?, ?, ?)",
		platform, chatID, userID, expiresAt, reason,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) DeleteTimedBan(id int64) error {
	_, err := d.conn.Exec("DELETE FROM timed_bans WHERE id = ?", id)
	return err
}

func (d *DB) GetPendingTimedBans() ([]TimedBan, error) {
	rows, err := d.conn.Query("SELECT id, platform, chat_id, user_id, expires_at, COALESCE(reason, '') FROM timed_bans")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var bans []TimedBan
	for rows.Next() {
		var b TimedBan
		if err := rows.Scan(&b.ID, &b.Platform, &b.ChatID, &b.UserID, &b.ExpiresAt, &b.Reason); err != nil {
			return nil, err
		}
		bans = append(bans, b)
	}
	return bans, rows.Err()
}

// --- Warnings ---

type Warning struct {
	ID        int64
	Platform  string
	UserID    string
	Reason    string
	WarnedBy  string
	Timestamp int64
}

func (d *DB) AddWarning(platform, userID, reason, warnedBy string) (int64, error) {
	res, err := d.conn.Exec(
		"INSERT INTO warnings (platform, user_id, reason, warned_by, timestamp) VALUES (?, ?, ?, ?, ?)",
		platform, userID, reason, warnedBy, time.Now().Unix(),
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) GetWarnings(platform, userID string) ([]Warning, error) {
	rows, err := d.conn.Query(
		"SELECT id, platform, user_id, COALESCE(reason, ''), warned_by, timestamp FROM warnings WHERE platform = ? AND user_id = ? ORDER BY id ASC",
		platform, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var warnings []Warning
	for rows.Next() {
		var w Warning
		if err := rows.Scan(&w.ID, &w.Platform, &w.UserID, &w.Reason, &w.WarnedBy, &w.Timestamp); err != nil {
			return nil, err
		}
		warnings = append(warnings, w)
	}
	return warnings, rows.Err()
}

func (d *DB) DeleteWarningByIndex(platform, userID string, index int) error {
	warnings, err := d.GetWarnings(platform, userID)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(warnings) {
		return fmt.Errorf("warning #%d out of range", index+1)
	}
	_, err = d.conn.Exec("DELETE FROM warnings WHERE id = ?", warnings[index].ID)
	return err
}

func (d *DB) GetWarningCount(platform, userID string) (int, error) {
	var count int
	err := d.conn.QueryRow("SELECT COUNT(*) FROM warnings WHERE platform = ? AND user_id = ?", platform, userID).Scan(&count)
	return count, err
}

// --- Mod Actions ---

func (d *DB) LogModAction(platform, moderatorID, targetID, action, reason string) error {
	_, err := d.conn.Exec(
		"INSERT INTO mod_actions (platform, moderator_id, target_id, action, reason, timestamp) VALUES (?, ?, ?, ?, ?, ?)",
		platform, moderatorID, targetID, action, reason, time.Now().Unix(),
	)
	return err
}

type KillEntry struct {
	UserID  string
	Kills   int
	Targets int
	Points  int
}

func (d *DB) KillLeaderboard(limit int) ([]KillEntry, error) {
	rows, err := d.conn.Query(`SELECT moderator_id, COUNT(*), COUNT(DISTINCT target_id) AS targets,
			COUNT(*) + COUNT(DISTINCT target_id) AS points
		FROM mod_actions
		WHERE platform = 'discord' AND action = 'kill'
		GROUP BY moderator_id
		ORDER BY points DESC, targets DESC, moderator_id
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []KillEntry
	for rows.Next() {
		var entry KillEntry
		if err := rows.Scan(&entry.UserID, &entry.Kills, &entry.Targets, &entry.Points); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// --- Cases ---

type Case struct {
	ID          int64
	CaseNumber  int64
	ActionType  string
	Platform    string
	TargetID    string
	ModeratorID string
	Reason      string
	Timestamp   int64
}

func (d *DB) CreateCase(platform, actionType, targetID, moderatorID, reason string) (*Case, error) {
	now := time.Now().Unix()

	// Use a transaction to prevent race conditions in case number generation
	tx, err := d.conn.Begin()
	if err != nil {
		return nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	// Get next case number within transaction
	var nextNum int64
	err = tx.QueryRow("SELECT COALESCE(MAX(case_number), 0) + 1 FROM cases").Scan(&nextNum)
	if err != nil {
		return nil, fmt.Errorf("getting next case number: %w", err)
	}

	res, err := tx.Exec(
		"INSERT INTO cases (case_number, action_type, platform, target_id, moderator_id, reason, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?)",
		nextNum, actionType, platform, targetID, moderatorID, reason, now,
	)
	if err != nil {
		return nil, fmt.Errorf("inserting case: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("getting insert ID: %w", err)
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing transaction: %w", err)
	}

	return &Case{
		ID:          id,
		CaseNumber:  nextNum,
		ActionType:  actionType,
		Platform:    platform,
		TargetID:    targetID,
		ModeratorID: moderatorID,
		Reason:      reason,
		Timestamp:   now,
	}, nil
}

func (d *DB) GetCase(caseNumber int64) (*Case, error) {
	var c Case
	err := d.conn.QueryRow(
		"SELECT id, case_number, action_type, platform, target_id, moderator_id, reason, timestamp FROM cases WHERE case_number = ?",
		caseNumber,
	).Scan(&c.ID, &c.CaseNumber, &c.ActionType, &c.Platform, &c.TargetID, &c.ModeratorID, &c.Reason, &c.Timestamp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (d *DB) GetCasesForUser(platform, userID string) ([]Case, error) {
	rows, err := d.conn.Query(
		"SELECT id, case_number, action_type, platform, target_id, moderator_id, reason, timestamp FROM cases WHERE platform = ? AND target_id = ? ORDER BY case_number DESC",
		platform, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cases []Case
	for rows.Next() {
		var c Case
		if err := rows.Scan(&c.ID, &c.CaseNumber, &c.ActionType, &c.Platform, &c.TargetID, &c.ModeratorID, &c.Reason, &c.Timestamp); err != nil {
			return nil, err
		}
		cases = append(cases, c)
	}
	return cases, rows.Err()
}

// --- Mutes ---

type Mute struct {
	ID        int64
	Platform  string
	ChatID    string
	UserID    string
	ExpiresAt int64
	Reason    string
}

func (d *DB) AddMute(platform, chatID, userID string, expiresAt int64, reason string) (int64, error) {
	res, err := d.conn.Exec(
		"INSERT INTO mutes (platform, chat_id, user_id, expires_at, reason) VALUES (?, ?, ?, ?, ?)",
		platform, chatID, userID, expiresAt, reason,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) DeleteMute(id int64) error {
	_, err := d.conn.Exec("DELETE FROM mutes WHERE id = ?", id)
	return err
}

func (d *DB) GetPendingMutes() ([]Mute, error) {
	rows, err := d.conn.Query("SELECT id, platform, chat_id, user_id, expires_at, COALESCE(reason, '') FROM mutes")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var mutes []Mute
	for rows.Next() {
		var m Mute
		if err := rows.Scan(&m.ID, &m.Platform, &m.ChatID, &m.UserID, &m.ExpiresAt, &m.Reason); err != nil {
			return nil, err
		}
		mutes = append(mutes, m)
	}
	return mutes, rows.Err()
}

// --- Nickname approvals ---

func (d *DB) ApproveNicknameChange(guildID, userID string) error {
	_, err := d.conn.Exec("INSERT OR IGNORE INTO nickname_approvals (guild_id, user_id) VALUES (?, ?)", guildID, userID)
	return err
}

func (d *DB) ConsumeNicknameApproval(guildID, userID string) (bool, error) {
	res, err := d.conn.Exec("DELETE FROM nickname_approvals WHERE guild_id = ? AND user_id = ?", guildID, userID)
	if err != nil {
		return false, err
	}
	count, err := res.RowsAffected()
	return count > 0, err
}

// --- Excluded Channels ---

func (d *DB) AddExcludedChannel(guildID, channelID string) error {
	_, err := d.conn.Exec("INSERT OR IGNORE INTO excluded_channels (guild_id, channel_id) VALUES (?, ?)", guildID, channelID)
	return err
}

func (d *DB) RemoveExcludedChannel(guildID, channelID string) error {
	_, err := d.conn.Exec("DELETE FROM excluded_channels WHERE guild_id = ? AND channel_id = ?", guildID, channelID)
	return err
}

func (d *DB) IsChannelExcluded(guildID, channelID string) (bool, error) {
	var count int
	err := d.conn.QueryRow("SELECT COUNT(*) FROM excluded_channels WHERE guild_id = ? AND channel_id = ?", guildID, channelID).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (d *DB) ListExcludedChannels(guildID string) ([]string, error) {
	rows, err := d.conn.Query("SELECT channel_id FROM excluded_channels WHERE guild_id = ?", guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var channels []string
	for rows.Next() {
		var ch string
		if err := rows.Scan(&ch); err != nil {
			return nil, err
		}
		channels = append(channels, ch)
	}
	return channels, rows.Err()
}

// --- Starboard and sobboard ---

type BoardEntry struct {
	ID             int64
	OriginalMsgID  string
	StarboardMsgID *string
	ChannelID      string
	GuildID        string
	AuthorID       string
	Content        string
	StarCount      int
	Timestamp      int64
}

func boardTable(board string) (string, error) {
	if board != "starboard" && board != "sobboard" {
		return "", fmt.Errorf("unknown board %q", board)
	}
	return board, nil
}

func (d *DB) GetBoardEntry(board, originalMsgID string) (*BoardEntry, error) {
	table, err := boardTable(board)
	if err != nil {
		return nil, err
	}
	var entry BoardEntry
	var starboardMsgID sql.NullString
	err = d.conn.QueryRow(
		fmt.Sprintf("SELECT id, original_msg_id, starboard_msg_id, channel_id, guild_id, author_id, content, star_count, timestamp FROM %s WHERE original_msg_id = ?", table),
		originalMsgID,
	).Scan(&entry.ID, &entry.OriginalMsgID, &starboardMsgID, &entry.ChannelID, &entry.GuildID, &entry.AuthorID, &entry.Content, &entry.StarCount, &entry.Timestamp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if starboardMsgID.Valid {
		entry.StarboardMsgID = &starboardMsgID.String
	}
	return &entry, nil
}

func (d *DB) AddBoardEntry(board, originalMsgID, channelID, guildID, authorID, content string, starCount int, timestamp int64) (*BoardEntry, error) {
	table, err := boardTable(board)
	if err != nil {
		return nil, err
	}
	res, err := d.conn.Exec(
		fmt.Sprintf("INSERT INTO %s (original_msg_id, channel_id, guild_id, author_id, content, star_count, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?)", table),
		originalMsgID, channelID, guildID, authorID, content, starCount, timestamp,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &BoardEntry{
		ID:            id,
		OriginalMsgID: originalMsgID,
		ChannelID:     channelID,
		GuildID:       guildID,
		AuthorID:      authorID,
		Content:       content,
		StarCount:     starCount,
		Timestamp:     timestamp,
	}, nil
}

func (d *DB) UpdateBoardEntry(board, originalMsgID string, starCount int, starboardMsgID *string) error {
	table, err := boardTable(board)
	if err != nil {
		return err
	}
	if starboardMsgID != nil {
		_, err = d.conn.Exec(
			fmt.Sprintf("UPDATE %s SET star_count = ?, starboard_msg_id = ? WHERE original_msg_id = ?", table),
			starCount, *starboardMsgID, originalMsgID,
		)
		return err
	}
	_, err = d.conn.Exec(
		fmt.Sprintf("UPDATE %s SET star_count = ? WHERE original_msg_id = ?", table),
		starCount, originalMsgID,
	)
	return err
}

func (d *DB) DeleteBoardEntry(board, originalMsgID string) error {
	table, err := boardTable(board)
	if err != nil {
		return err
	}
	_, err = d.conn.Exec(fmt.Sprintf("DELETE FROM %s WHERE original_msg_id = ?", table), originalMsgID)
	return err
}

func (d *DB) GetBoardEntryByStarboardMsgID(board, starboardMsgID string) (*BoardEntry, error) {
	table, err := boardTable(board)
	if err != nil {
		return nil, err
	}
	var entry BoardEntry
	var sbMsgID sql.NullString
	err = d.conn.QueryRow(
		fmt.Sprintf("SELECT id, original_msg_id, starboard_msg_id, channel_id, guild_id, author_id, content, star_count, timestamp FROM %s WHERE starboard_msg_id = ?", table),
		starboardMsgID,
	).Scan(&entry.ID, &entry.OriginalMsgID, &sbMsgID, &entry.ChannelID, &entry.GuildID, &entry.AuthorID, &entry.Content, &entry.StarCount, &entry.Timestamp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if sbMsgID.Valid {
		entry.StarboardMsgID = &sbMsgID.String
	}
	return &entry, nil
}

func (d *DB) GetAllBoardEntries(board string) ([]*BoardEntry, error) {
	table, err := boardTable(board)
	if err != nil {
		return nil, err
	}
	rows, err := d.conn.Query(
		fmt.Sprintf("SELECT id, original_msg_id, starboard_msg_id, channel_id, guild_id, author_id, content, star_count, timestamp FROM %s", table),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []*BoardEntry
	for rows.Next() {
		var entry BoardEntry
		var sbMsgID sql.NullString
		err := rows.Scan(&entry.ID, &entry.OriginalMsgID, &sbMsgID, &entry.ChannelID, &entry.GuildID, &entry.AuthorID, &entry.Content, &entry.StarCount, &entry.Timestamp)
		if err != nil {
			return nil, err
		}
		if sbMsgID.Valid {
			entry.StarboardMsgID = &sbMsgID.String
		}
		entries = append(entries, &entry)
	}
	return entries, rows.Err()
}
