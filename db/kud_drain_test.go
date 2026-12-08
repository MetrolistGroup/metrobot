package db

import (
	"path/filepath"
	"testing"
)

func TestKudDrainPerHour(t *testing.T) {
	for balance, want := range map[int64]int64{
		0:             0,
		KudDrainFloor: 0,
		10_024_000:    40,                            // 24k * 4% / 24
		1_042_513_413: (3_600_000 + 75_401_073) / 24, // top wallet on 2026-12-08
		maxKudBalance: 29_999_999_816_666,            // no overflow at the balance cap
	} {
		if got := KudDrainPerHour(balance); got != want {
			t.Errorf("KudDrainPerHour(%d) = %d, want %d", balance, got, want)
		}
	}
	// Repeated passes approach the floor but never cross it.
	balance := int64(1_042_513_413)
	for range 24 * 3650 {
		balance -= KudDrainPerHour(balance)
	}
	if balance < KudDrainFloor {
		t.Fatalf("drained below floor: %d", balance)
	}
}

func TestDrainKudOnlyActiveWallets(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "bot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.conn.Exec(`INSERT INTO kudos(user_id,balance) VALUES('active',1042513413),('idle',50000000),('small',5000000);
		INSERT INTO kud_stats(user_id,played,wagered,paid) VALUES('active',3,100,200),('small',1,10,0)`); err != nil {
		t.Fatal(err)
	}
	if err := d.HoldKud("round", "plinko", "active", 1_000_000); err != nil {
		t.Fatal(err)
	}
	cut := KudDrainPerHour(1_041_513_413)
	if total, err := d.DrainKud(); err != nil || total != cut {
		t.Fatalf("drain = %d %v, want %d", total, err, cut)
	}
	for user, want := range map[string]int64{"active": 1_041_513_413 - cut, "idle": 50_000_000, "small": 5_000_000} {
		if got, _ := d.Kudos(user); got != want {
			t.Errorf("%s = %d, want %d", user, got, want)
		}
	}
	a, _ := d.KudAccount("active")
	if a.Held != 1_000_000 || a.Played != 3 || a.Wagered != 100+cut || a.Paid-a.Wagered != 100-cut {
		t.Errorf("drain must touch only balance and wagered: %+v", a)
	}
	// No new games since the last pass means no drain.
	if total, err := d.DrainKud(); err != nil || total != 0 {
		t.Fatalf("second drain = %d %v, want 0", total, err)
	}
}
