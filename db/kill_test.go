package db

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestKillLeaderboardIncludesHistoryAndNewKills(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bot.db")
	database, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.conn.Exec("DROP INDEX discord_kills"); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ platform, caller, target, action string }{
		{"discord", "a", "1", "kill"},
		{"discord", "a", "1", "kill"},
		{"discord", "a", "1", "kill"},
		{"discord", "c", "1", "kill"},
		{"discord", "c", "2", "kill"},
		{"discord", "b", "1", "kill"},
		{"discord", "b", "2", "kill"},
		{"discord", "a", "2", "timeout"},
		{"telegram", "a", "3", "kill"},
	} {
		if err := database.LogModAction(row.platform, row.caller, row.target, row.action, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	database, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	want := []KillEntry{{"b", 2, 2, 4}, {"c", 2, 2, 4}, {"a", 3, 1, 4}}
	for _, limit := range []int{10, 2, 0, 10} {
		got, err := database.KillLeaderboard(limit)
		if err != nil || !slices.Equal(got, want[:min(limit, len(want))]) {
			t.Fatalf("limit %d: entries = %+v, err = %v", limit, got, err)
		}
	}
	if err := database.LogModAction("discord", "a", "2", "kill", ""); err != nil {
		t.Fatal(err)
	}
	got, err := database.KillLeaderboard(1)
	if err != nil || !slices.Equal(got, []KillEntry{{"a", 4, 2, 6}}) {
		t.Fatalf("after new kill: entries = %+v, err = %v", got, err)
	}
}
