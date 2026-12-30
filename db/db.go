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
	if err := d.pruneLookupCache(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("pruning lookup cache: %w", err)
	}

	return d, nil
}

func (d *DB) Close() error {
	return d.conn.Close()
}

func (d *DB) migrate() error {
	migrations := []string{
		`CREATE TABLE IF NOT EXISTS crowd_control (
 guild TEXT NOT NULL, channel TEXT PRIMARY KEY, expires INTEGER NOT NULL,
 original INTEGER NOT NULL, current INTEGER NOT NULL, pending INTEGER NOT NULL,
 peak INTEGER NOT NULL, manual INTEGER NOT NULL, reviewed INTEGER NOT NULL,
 missed INTEGER NOT NULL, flags INTEGER NOT NULL, tokens INTEGER NOT NULL
 )`,
		`CREATE TABLE IF NOT EXISTS crowd_batches (sent INTEGER NOT NULL)`,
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

// scanner is a *sql.Row or *sql.Rows.
type scanner interface{ Scan(dest ...any) error }

// queryAll collects every row that query returns.
func queryAll[T any](d *DB, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := d.conn.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []T
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// --- Lookup cache, shared by the spec sites, Wolfram|Alpha and currency rates ---

// lookupCacheMaxAge is the longest TTL any caller uses.
const lookupCacheMaxAge = 7 * 24 * time.Hour

// pruneLookupCache drops rows nobody asked for again; reads only remove the key they hit.
func (d *DB) pruneLookupCache() error {
	_, err := d.conn.Exec("DELETE FROM gsmarena_cache WHERE fetched_at < ?", time.Now().Add(-lookupCacheMaxAge).Unix())
	return err
}

func (d *DB) GetGSMArenaCache(key string, ttl time.Duration) ([]byte, bool, error) {
	body, _, found, err := d.GetGSMArenaCacheEntry(key, ttl)
	return body, found, err
}

// GetGSMArenaCacheEntry also returns when the body was stored.
func (d *DB) GetGSMArenaCacheEntry(key string, ttl time.Duration) ([]byte, time.Time, bool, error) {
	var body []byte
	var stored int64
	err := d.conn.QueryRow("SELECT body, fetched_at FROM gsmarena_cache WHERE cache_key = ?", key).Scan(&body, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, false, err
	}
	fetchedAt := time.Unix(stored, 0)
	if time.Since(fetchedAt) >= ttl {
		_, _ = d.conn.Exec("DELETE FROM gsmarena_cache WHERE cache_key = ?", key)
		return nil, time.Time{}, false, nil
	}
	return body, fetchedAt, true, nil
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
	return queryAll(d, func(row scanner) (note NoteSummary, err error) {
		err = row.Scan(&note.Name, &note.ShortDesc)
		return note, err
	}, "SELECT name, short_desc FROM notes ORDER BY name")
}

func (d *DB) AddNote(name, shortDesc, content string) error {
	_, err := d.conn.Exec("INSERT INTO notes (name, short_desc, content) VALUES (?, ?, ?)", name, shortDesc, content)
	return err
}

func (d *DB) EditNote(name, shortDesc, content string) error {
	res, err := d.conn.Exec("UPDATE notes SET short_desc = ?, content = ?, markup_enabled = 1 WHERE name = ?", shortDesc, content, name)
	return requireNote(res, err, name)
}

func (d *DB) RenameNote(oldName, newName string) error {
	res, err := d.conn.Exec("UPDATE notes SET name = ? WHERE name = ?", newName, oldName)
	return requireNote(res, err, oldName)
}

func (d *DB) DeleteNote(name string) error {
	res, err := d.conn.Exec("DELETE FROM notes WHERE name = ?", name)
	return requireNote(res, err, name)
}

func requireNote(res sql.Result, err error, name string) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("note %q not found", name)
	}
	return nil
}

// Legacy admin rows are retained for migration; authorization never reads them.

func (d *DB) AddAdmin(platform, userID, addedBy string) error {
	_, err := d.conn.Exec("INSERT OR IGNORE INTO admins (platform, user_id, added_by) VALUES (?, ?, ?)", platform, userID, addedBy)
	return err
}

// --- Timed bans and mutes ---

// Punishment is a stored timed ban or mute waiting to expire.
type Punishment struct {
	ID        int64
	Platform  string
	ChatID    string
	UserID    string
	ExpiresAt int64
	Reason    string
}

func (d *DB) addPunishment(table, platform, chatID, userID string, expiresAt int64, reason string) (int64, error) {
	res, err := d.conn.Exec(
		"INSERT INTO "+table+" (platform, chat_id, user_id, expires_at, reason) VALUES (?, ?, ?, ?, ?)",
		platform, chatID, userID, expiresAt, reason,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) pendingPunishments(table string) ([]Punishment, error) {
	return queryAll(d, func(row scanner) (p Punishment, err error) {
		err = row.Scan(&p.ID, &p.Platform, &p.ChatID, &p.UserID, &p.ExpiresAt, &p.Reason)
		return p, err
	}, "SELECT id, platform, chat_id, user_id, expires_at, COALESCE(reason, '') FROM "+table)
}

func (d *DB) AddTimedBan(platform, chatID, userID string, expiresAt int64, reason string) (int64, error) {
	return d.addPunishment("timed_bans", platform, chatID, userID, expiresAt, reason)
}

func (d *DB) DeleteTimedBan(id int64) error {
	_, err := d.conn.Exec("DELETE FROM timed_bans WHERE id = ?", id)
	return err
}

func (d *DB) GetPendingTimedBans() ([]Punishment, error) { return d.pendingPunishments("timed_bans") }

func (d *DB) AddMute(platform, chatID, userID string, expiresAt int64, reason string) (int64, error) {
	return d.addPunishment("mutes", platform, chatID, userID, expiresAt, reason)
}

func (d *DB) DeleteMute(id int64) error {
	_, err := d.conn.Exec("DELETE FROM mutes WHERE id = ?", id)
	return err
}

func (d *DB) GetPendingMutes() ([]Punishment, error) { return d.pendingPunishments("mutes") }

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
	return queryAll(d, func(row scanner) (w Warning, err error) {
		err = row.Scan(&w.ID, &w.Platform, &w.UserID, &w.Reason, &w.WarnedBy, &w.Timestamp)
		return w, err
	}, "SELECT id, platform, user_id, COALESCE(reason, ''), warned_by, timestamp FROM warnings WHERE platform = ? AND user_id = ? ORDER BY id ASC",
		platform, userID)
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
	return queryAll(d, func(row scanner) (entry KillEntry, err error) {
		err = row.Scan(&entry.UserID, &entry.Kills, &entry.Targets, &entry.Points)
		return entry, err
	}, `SELECT moderator_id, COUNT(*), COUNT(DISTINCT target_id) AS targets,
			COUNT(*) + COUNT(DISTINCT target_id) AS points
		FROM mod_actions
		WHERE platform = 'discord' AND action = 'kill'
		GROUP BY moderator_id
		ORDER BY points DESC, targets DESC, moderator_id
		LIMIT ?`, limit)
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

func (d *DB) GetCasesForUser(platform, userID string) ([]Case, error) {
	return queryAll(d, func(row scanner) (c Case, err error) {
		err = row.Scan(&c.ID, &c.CaseNumber, &c.ActionType, &c.Platform, &c.TargetID, &c.ModeratorID, &c.Reason, &c.Timestamp)
		return c, err
	}, "SELECT id, case_number, action_type, platform, target_id, moderator_id, reason, timestamp FROM cases WHERE platform = ? AND target_id = ? ORDER BY case_number DESC",
		platform, userID)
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

const boardColumns = "id, original_msg_id, starboard_msg_id, channel_id, guild_id, author_id, content, star_count, timestamp"

func scanBoardEntry(row scanner) (*BoardEntry, error) {
	var entry BoardEntry
	err := row.Scan(&entry.ID, &entry.OriginalMsgID, &entry.StarboardMsgID, &entry.ChannelID, &entry.GuildID, &entry.AuthorID, &entry.Content, &entry.StarCount, &entry.Timestamp)
	if err != nil {
		return nil, err
	}
	return &entry, nil
}

// boardEntryBy returns nil when no row has value in column.
func (d *DB) boardEntryBy(board, column, value string) (*BoardEntry, error) {
	table, err := boardTable(board)
	if err != nil {
		return nil, err
	}
	entry, err := scanBoardEntry(d.conn.QueryRow(fmt.Sprintf("SELECT %s FROM %s WHERE %s = ?", boardColumns, table, column), value))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return entry, err
}

func (d *DB) GetBoardEntry(board, originalMsgID string) (*BoardEntry, error) {
	return d.boardEntryBy(board, "original_msg_id", originalMsgID)
}

func (d *DB) GetBoardEntryByStarboardMsgID(board, starboardMsgID string) (*BoardEntry, error) {
	return d.boardEntryBy(board, "starboard_msg_id", starboardMsgID)
}

func (d *DB) GetAllBoardEntries(board string) ([]*BoardEntry, error) {
	table, err := boardTable(board)
	if err != nil {
		return nil, err
	}
	return queryAll(d, scanBoardEntry, fmt.Sprintf("SELECT %s FROM %s", boardColumns, table))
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
