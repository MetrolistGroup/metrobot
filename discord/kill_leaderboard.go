package discord

import (
	"fmt"
	"strings"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
	"go.uber.org/zap"
)

type killLeaderboardScanStats struct {
	channels   int
	messages   int
	imported   int
	unresolved int
	failures   int
}

func isKillTriggerContent(content string) bool {
	switch strings.ToLower(strings.TrimSpace(content)) {
	case "ok garmin kill", "france modération guillotine":
		return true
	default:
		return false
	}
}

func isKillConfirmationContent(content string) bool {
	return strings.EqualFold(strings.TrimSpace(content), "Target eliminated.")
}

func (b *Bot) handleKillLeaderboard(s *bot.Client, m *discord.Message) {
	status, err := b.DB.KillLeaderboardSetupStatus(b.Config.DiscordGuildID)
	if err != nil {
		b.Logger.Error("failed to read kill leaderboard setup status", zap.Error(err))
		b.kudosText(s, m, "The kill leaderboard is unavailable right now.")
		return
	}
	if status == "" {
		b.kudosText(s, m, "The kill leaderboard hasn't been initialized yet. Ask a server manager to run `/klbsetup`.")
		return
	}

	entries, err := b.DB.KillLeaderboard(b.Config.DiscordGuildID, 10)
	if err != nil {
		b.Logger.Error("failed to load kill leaderboard", zap.Error(err))
		b.kudosText(s, m, "The kill leaderboard is unavailable right now.")
		return
	}

	var out strings.Builder
	out.WriteString("**Kill leaderboard**\n")
	if len(entries) == 0 {
		out.WriteString("No confirmed eliminations yet.\n")
	}
	for index, entry := range entries {
		fmt.Fprintf(&out, "%d. <@%s> · %d kill", index+1, entry.UserID, entry.Kills)
		if entry.Kills != 1 {
			out.WriteByte('s')
		}
		out.WriteByte('\n')
	}
	if status != "ready" {
		out.WriteString("-# Historical scan is incomplete. A server manager can rerun `/klbsetup` to continue.\n")
	}
	b.kudosText(s, m, out.String())
}

func (b *Bot) handleKillLeaderboardSetup(s *bot.Client, i *events.ApplicationCommandInteractionCreate, callerID string) {
	if err := deferResponse(s, i, true); err != nil {
		b.Logger.Error("failed to defer klbsetup response", zap.Error(err))
		return
	}
	if err := b.bannerFor(s).HasPermission(callerID, "klbsetup"); err != nil {
		_ = editDeferredResponse(s, i, permissionDenial(err))
		return
	}
	if b.DB == nil {
		_ = editDeferredResponse(s, i, "The database is unavailable; the kill leaderboard cannot be initialized.")
		return
	}

	started, err := b.DB.StartKillLeaderboardSetup(b.Config.DiscordGuildID)
	if err != nil {
		b.Logger.Error("failed to start kill leaderboard setup", zap.Error(err))
		_ = editDeferredResponse(s, i, "Couldn't initialize the kill leaderboard.")
		return
	}
	if !started {
		_ = editDeferredResponse(s, i, "The kill leaderboard is already initialized. Use `>>klb` to view it.")
		return
	}

	stats := b.scanHistoricalKillLeaderboard(s)
	if stats.failures > 0 {
		_ = editDeferredResponse(s, i, fmt.Sprintf(
			"Historical scan is incomplete: checked %d channels and %d messages, imported %d confirmed kills, and couldn't scan %d channel/thread histories. Grant Metrobot View Channel + Read Message History (and access to joined private threads where applicable), then rerun `/klbsetup` to continue. The scan is safe to rerun.",
			stats.channels, stats.messages, stats.imported, stats.failures,
		))
		return
	}
	if err := b.DB.CompleteKillLeaderboardSetup(b.Config.DiscordGuildID); err != nil {
		b.Logger.Error("failed to complete kill leaderboard setup", zap.Error(err))
		_ = editDeferredResponse(s, i, "The historical scan finished, but saving its completion status failed. Rerun `/klbsetup` to safely finish.")
		return
	}

	_ = editDeferredResponse(s, i, fmt.Sprintf(
		"Kill leaderboard initialized. Scanned %d accessible channels/threads and %d messages; imported %d confirmed kills. %d historical confirmations could not be attributed because their source messages were unavailable. New successful eliminations will now be counted automatically. Use `>>klb` to view the leaderboard.",
		stats.channels, stats.messages, stats.imported, stats.unresolved,
	))
}

// trackKillConfirmation handles gateway-delivered confirmations as a second
// idempotent path. It also recovers a live count if the direct DB write in
// handleGarminKill encountered a transient failure.
func (b *Bot) trackKillConfirmation(s *bot.Client, confirmation *discord.Message) {
	if b.DB == nil || confirmation == nil || s == nil ||
		confirmation.Author.ID != s.ID() ||
		!isKillConfirmationContent(confirmation.Content) ||
		snowflakeString(confirmation.GuildID) != b.Config.DiscordGuildID ||
		confirmation.MessageReference == nil || confirmation.MessageReference.MessageID == nil {
		return
	}

	source, err := s.Rest.GetMessage(confirmation.ChannelID, *confirmation.MessageReference.MessageID)
	if err != nil {
		b.Logger.Warn("couldn't resolve source message for live kill confirmation",
			zap.String("confirmation", confirmation.ID.String()), zap.Error(err))
		return
	}
	if source.Author.ID == 0 || source.Author.Bot || !isKillTriggerContent(source.Content) {
		return
	}

	if _, err := b.DB.RecordKillLeaderboardEvent(
		b.Config.DiscordGuildID,
		source.ID.String(),
		confirmation.ID.String(),
		source.Author.ID.String(),
		time.Now(),
	); err != nil {
		b.Logger.Error("failed to record live kill confirmation",
			zap.String("confirmation", confirmation.ID.String()), zap.Error(err))
	}
}

func (b *Bot) scanHistoricalKillLeaderboard(s *bot.Client) killLeaderboardScanStats {
	var stats killLeaderboardScanStats
	guildID := snowflakeID(b.Config.DiscordGuildID)
	channels, err := s.Rest.GetGuildChannels(guildID)
	if err != nil {
		b.Logger.Error("failed to list guild channels for kill leaderboard setup", zap.Error(err))
		stats.failures++
		return stats
	}

	channelIDs := make(map[snowflake.ID]struct{})
	threadParentIDs := make([]snowflake.ID, 0)
	for _, channel := range channels {
		switch channel.Type() {
		case discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews:
			channelIDs[channel.ID()] = struct{}{}
			threadParentIDs = append(threadParentIDs, channel.ID())
		case discord.ChannelTypeGuildForum, discord.ChannelTypeGuildMedia:
			threadParentIDs = append(threadParentIDs, channel.ID())
		}
	}

	active, err := s.Rest.GetActiveGuildThreads(guildID)
	if err != nil {
		b.Logger.Warn("failed to list active guild threads for kill leaderboard setup", zap.Error(err))
		stats.failures++
	} else if active != nil {
		for _, thread := range active.Threads {
			channelIDs[thread.ID()] = struct{}{}
		}
	}

	for _, parentID := range threadParentIDs {
		for _, fetch := range []struct {
			name string
			call func(snowflake.ID, time.Time, int) (*discord.GetThreads, error)
		}{
			{name: "public", call: func(id snowflake.ID, before time.Time, limit int) (*discord.GetThreads, error) {
				return s.Rest.GetPublicArchivedThreads(id, before, limit)
			}},
			{name: "private", call: func(id snowflake.ID, before time.Time, limit int) (*discord.GetThreads, error) {
				page, err := s.Rest.GetPrivateArchivedThreads(id, before, limit)
				if err == nil {
					return page, nil
				}
				// Fall back to private threads Metrobot has joined when it lacks
				// permission to enumerate every archived private thread.
				return s.Rest.GetJoinedPrivateArchivedThreads(id, before, limit)
			}},
		} {
			before := time.Time{}
			for {
				page, err := fetch.call(parentID, before, 100)
				if err != nil {
					b.Logger.Warn("failed to list archived threads for kill leaderboard setup",
						zap.String("kind", fetch.name), zap.String("parent", parentID.String()), zap.Error(err))
					stats.failures++
					break
				}
				if page == nil || len(page.Threads) == 0 {
					break
				}
				for _, thread := range page.Threads {
					channelIDs[thread.ID()] = struct{}{}
				}
				if !page.HasMore {
					break
				}
				next := page.Threads[len(page.Threads)-1].ThreadMetadata.ArchiveTimestamp
				if next.IsZero() || (!before.IsZero() && !next.Before(before)) {
					break
				}
				before = next
			}
		}
	}

	stats.channels = len(channelIDs)
	for channelID := range channelIDs {
		b.scanKillLeaderboardChannel(s, channelID, &stats)
	}
	return stats
}

func (b *Bot) scanKillLeaderboardChannel(s *bot.Client, channelID snowflake.ID, stats *killLeaderboardScanStats) {
	var before snowflake.ID
	for {
		messages, err := s.Rest.GetMessages(channelID, 0, before, 0, 100)
		if err != nil {
			b.Logger.Warn("failed to scan channel history for kill leaderboard",
				zap.String("channel", channelID.String()), zap.Error(err))
			stats.failures++
			return
		}
		if len(messages) == 0 {
			return
		}

		stats.messages += len(messages)
		for _, confirmation := range messages {
			if confirmation.Author.ID != s.ID() || !isKillConfirmationContent(confirmation.Content) ||
				confirmation.MessageReference == nil || confirmation.MessageReference.MessageID == nil {
				continue
			}

			sourceID := *confirmation.MessageReference.MessageID
			source, err := s.Rest.GetMessage(channelID, sourceID)
			if err != nil {
				// A deleted source cannot be safely attributed to a user.
				stats.unresolved++
				continue
			}
			if source.Author.ID == 0 || source.Author.Bot || !isKillTriggerContent(source.Content) {
				continue
			}

			inserted, err := b.DB.RecordKillLeaderboardEvent(
				b.Config.DiscordGuildID,
				source.ID.String(),
				confirmation.ID.String(),
				source.Author.ID.String(),
				time.Now(),
			)
			if err != nil {
				b.Logger.Error("failed to import historical kill leaderboard event",
					zap.String("source", source.ID.String()), zap.Error(err))
				stats.failures++
				continue
			}
			if inserted {
				stats.imported++
			}
		}

		if len(messages) < 100 {
			return
		}
		before = messages[len(messages)-1].ID
	}
}
