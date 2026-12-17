package db

import (
	"path/filepath"
	"testing"
	"time"
)

func TestKillLeaderboardSetupAndIdempotentEvents(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), "bot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	now := time.Unix(1_800_000_000, 0)
	inserted, err := database.RecordKillLeaderboardEvent("guild", "source-1", "confirmation-1", "user-1", now)
	if err != nil || inserted {
		t.Fatalf("event before setup = %v, %v; want false, nil", inserted, err)
	}

	started, err := database.StartKillLeaderboardSetup("guild")
	if err != nil || !started {
		t.Fatalf("start setup = %v, %v; want true, nil", started, err)
	}
	if status, err := database.KillLeaderboardSetupStatus("guild"); err != nil || status != "scanning" {
		t.Fatalf("setup status = %q, %v; want scanning, nil", status, err)
	}

	inserted, err = database.RecordKillLeaderboardEvent("guild", "source-1", "confirmation-1", "user-1", now)
	if err != nil || !inserted {
		t.Fatalf("first event = %v, %v; want true, nil", inserted, err)
	}
	inserted, err = database.RecordKillLeaderboardEvent("guild", "source-1", "confirmation-1", "user-1", now)
	if err != nil || inserted {
		t.Fatalf("duplicate event = %v, %v; want false, nil", inserted, err)
	}
	inserted, err = database.RecordKillLeaderboardEvent("guild", "source-2", "confirmation-2", "user-1", now)
	if err != nil || !inserted {
		t.Fatalf("second event = %v, %v; want true, nil", inserted, err)
	}
	inserted, err = database.RecordKillLeaderboardEvent("guild", "source-3", "confirmation-3", "user-2", now)
	if err != nil || !inserted {
		t.Fatalf("third event = %v, %v; want true, nil", inserted, err)
	}

	if err := database.CompleteKillLeaderboardSetup("guild"); err != nil {
		t.Fatal(err)
	}
	started, err = database.StartKillLeaderboardSetup("guild")
	if err != nil || started {
		t.Fatalf("repeat setup = %v, %v; want false, nil", started, err)
	}

	entries, err := database.KillLeaderboard("guild", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].UserID != "user-1" || entries[0].Kills != 2 || entries[1].UserID != "user-2" || entries[1].Kills != 1 {
		t.Fatalf("leaderboard = %#v; want user-1:2, user-2:1", entries)
	}
}
