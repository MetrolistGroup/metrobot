package db

import "math"

// KudDrainFloor is the balance the drain never takes a wallet below.
const KudDrainFloor int64 = 10_000_000

// kudDrainBands are daily rates on the part of a wallet above each floor.
var kudDrainBands = []struct {
	floor int64
	rate  float64
}{{KudDrainFloor, 0.04}, {100_000_000, 0.08}}

// KudDrainPerHour returns what one hourly pass takes from a balance.
func KudDrainPerHour(balance int64) int64 {
	var daily float64
	for i, band := range kudDrainBands {
		top := balance
		if i+1 < len(kudDrainBands) {
			top = min(balance, kudDrainBands[i+1].floor)
		}
		if top > band.floor {
			daily += float64(top-band.floor) * band.rate
		}
	}
	return int64(math.Floor(daily / 24))
}

// DrainKud takes one hour of drain from wallets above the floor that settled a game since the
// last pass; idle balances are left alone. The cut is booked as wagered so Net on >>kud still
// matches the balance. Returns the total removed.
func (d *DB) DrainKud() (int64, error) {
	tx, err := d.conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT k.user_id,k.balance,s.played FROM kudos k
		JOIN kud_stats s ON s.user_id=k.user_id LEFT JOIN kud_drain_seen d ON d.user_id=k.user_id
		WHERE s.played>COALESCE(d.played,0)`)
	if err != nil {
		return 0, err
	}
	type cut struct {
		user           string
		amount, played int64
	}
	var cuts []cut
	for rows.Next() {
		var c cut
		var balance int64
		if err := rows.Scan(&c.user, &balance, &c.played); err != nil {
			rows.Close()
			return 0, err
		}
		c.amount = KudDrainPerHour(balance)
		cuts = append(cuts, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var total int64
	for _, c := range cuts {
		if _, err := tx.Exec(`INSERT INTO kud_drain_seen(user_id,played) VALUES(?,?)
			ON CONFLICT(user_id) DO UPDATE SET played=excluded.played`, c.user, c.played); err != nil {
			return 0, err
		}
		if c.amount == 0 {
			continue
		}
		if _, err := tx.Exec(`UPDATE kudos SET balance=balance-? WHERE user_id=?`, c.amount, c.user); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`UPDATE kud_stats SET wagered=wagered+? WHERE user_id=?`, c.amount, c.user); err != nil {
			return 0, err
		}
		total += c.amount
	}
	return total, tx.Commit()
}
