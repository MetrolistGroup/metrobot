package db

import "time"

// Pending records an intended Discord edit across a crash between PATCH and commit.
type CrowdSession struct {
	Guild, Channel                   string
	Expires                          int64
	Original, Current, Pending, Peak int
	Manual                           bool
	Reviewed, Missed, Flags, Tokens  int
}

func (d *DB) SaveCrowd(s CrowdSession) error {
	_, err := d.conn.Exec(`INSERT OR REPLACE INTO crowd_control
 (guild,channel,expires,original,current,pending,peak,manual,reviewed,missed,flags,tokens)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, s.Guild, s.Channel, s.Expires, s.Original, s.Current, s.Pending, s.Peak, s.Manual, s.Reviewed, s.Missed, s.Flags, s.Tokens)
	return err
}

func (d *DB) CrowdSessions(guild string) ([]CrowdSession, error) {
	return queryAll(d, func(row scanner) (CrowdSession, error) {
		s := CrowdSession{Guild: guild}
		err := row.Scan(&s.Channel, &s.Expires, &s.Original, &s.Current, &s.Pending, &s.Peak, &s.Manual, &s.Reviewed, &s.Missed, &s.Flags, &s.Tokens)
		return s, err
	}, `SELECT channel,expires,original,current,pending,peak,manual,reviewed,missed,flags,tokens
 FROM crowd_control WHERE guild=?`, guild)
}

func (d *DB) DeleteCrowd(channel string) error {
	_, err := d.conn.Exec("DELETE FROM crowd_control WHERE channel=?", channel)
	return err
}

// Sessions share a rolling budget, including after a restart or an early stop.
func (d *DB) ReserveCrowdBatch(now time.Time) (bool, error) {
	tx, err := d.conn.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM crowd_batches WHERE sent<=?", now.Add(-30*time.Minute).Unix()); err != nil {
		return false, err
	}
	r, err := tx.Exec("INSERT INTO crowd_batches(sent) SELECT ? WHERE (SELECT count(*) FROM crowd_batches)<60", now.Unix())
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, tx.Commit()
}
