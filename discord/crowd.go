package discord

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/MetrolistGroup/metrobot/db"
	"github.com/MetrolistGroup/metrobot/util"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"go.uber.org/zap"
)

type crowdEvent struct {
	id, author string
	at         time.Time
	count      bool
}

// Only the input channel and overflow counter are touched on the gateway path.
type crowdSession struct {
	db.CrowdSession
	input                           chan crowdEvent
	overflow                        atomic.Int64
	recent, queue                   []crowdEvent
	history                         []string
	lastChange, quietSince, retryAt time.Time
	result                          chan crowdResult
	cancel                          context.CancelFunc
	inFlight                        int
	incidents                       map[string]*crowdIncident
	gap                             bool
}

func newCrowdSession(s db.CrowdSession) *crowdSession {
	return &crowdSession{CrowdSession: s, input: make(chan crowdEvent, 512), incidents: make(map[string]*crowdIncident)}
}

func crowdCommand(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if len(text) < len("ok garmin crowd control") || !strings.EqualFold(text[:2], "ok") {
		return "", false
	}
	fields := strings.Fields(strings.ToLower(text))
	if len(fields) < 4 || (fields[0] != "ok" && fields[0] != "okay") || fields[1] != "garmin" || fields[2] != "crowd" || fields[3] != "control" {
		return "", false
	}
	return strings.Join(fields[4:], " "), true
}

func (b *Bot) crowdActive(channel string) bool {
	_, ok := b.crowds.Load(channel)
	return ok
}

func (b *Bot) handleCrowdCommand(client *bot.Client, m *discord.Message, args string) {
	reply := func(text string) {
		if _, err := client.Rest.CreateMessage(m.ChannelID, *noPingMessage(text)); err != nil {
			b.Logger.Warn("crowd command reply failed", zap.Error(err))
		}
	}
	id := m.ChannelID.String()
	log := b.discordSettings().Logging.CaseChannelID
	ch, err := client.Rest.GetChannel(m.ChannelID)
	channel, ok := ch.(discord.GuildMessageChannel)
	if err != nil || !ok || channel.GuildID().String() != b.Config.DiscordGuildID || (channel.Type() != discord.ChannelTypeGuildText && !isThread(channel)) {
		reply("Use crowd control in a server text channel or thread.")
		return
	}
	action := "crowd-control"
	if isThread(channel) {
		action = "crowd-thread"
	}
	banner := b.bannerFor(client)
	if err := banner.HasChannelPermission(m.Author.ID.String(), action, m.ChannelID); err != nil {
		reply(permissionDenial(err))
		return
	}
	if args != "status" && args != "off" {
		if _, err := util.ParseDuration(args); err != nil {
			reply("Use `ok garmin crowd control 30 minutes`, `status` or `off`.")
			return
		}
		if b.crowdDecisions == nil || snowflakeID(log) == 0 || b.eventLogExcluded(client, b.Config.DiscordGuildID, id) || id == log || snowflakeString(channel.ParentID()) == log {
			reply("Crowd control needs AI review and a separate staff log channel.")
			return
		}
		if banner.HasChannelPermission(discordBotUserID(client).String(), action, m.ChannelID) != nil {
			reply("I need permission to manage this channel or thread.")
			return
		}
	}
	response, err := b.changeCrowd(id, args, time.Now())
	if err != nil {
		b.Logger.Error("crowd control change failed", zap.Error(err))
		reply("Crowd control couldn't complete the change. Check status and my channel permissions.")
		return
	}
	reply(response)
}

func (b *Bot) changeCrowd(id, args string, now time.Time) (string, error) {
	b.crowdMu.Lock()
	defer b.crowdMu.Unlock()
	value, ok := b.crowds.Load(id)
	s, _ := value.(*crowdSession)
	if ok && (args == "off" || s.Expires <= now.Unix()) {
		// A new session must start from the restored value, not the pre-expiry snapshot.
		s.Expires = now.Unix()
		if err := b.DB.SaveCrowd(s.CrowdSession); err != nil {
			return "", err
		}
		if err := b.endCrowd(s); err != nil {
			return "", err
		}
		ok = false
	}
	if args == "off" {
		return "Crowd control is off.", nil
	}
	if args == "status" && !ok {
		return "Crowd control is off.", nil
	}
	// Read after any queued slowmode change and any previous session's restoration.
	ch, err := b.Client.Rest.GetChannel(snowflakeID(id))
	if err != nil {
		return "", err
	}
	channel, valid := ch.(discord.GuildMessageChannel)
	if !valid || channel.GuildID().String() != b.Config.DiscordGuildID {
		return "", fmt.Errorf("crowd channel no longer available")
	}
	if args == "status" {
		if channel.RateLimitPerUser() != s.Current && s.Pending < 0 {
			s.Manual = true
			s.Current = channel.RateLimitPerUser()
			if err := b.DB.SaveCrowd(s.CrowdSession); err != nil {
				return "", err
			}
		}
		return fmt.Sprintf("Ends <t:%d:R>. %s", s.Expires, s.status()), nil
	}
	duration, err := util.ParseDuration(args)
	if err != nil {
		return "", err
	}
	if !ok {
		initial := channel.RateLimitPerUser()
		s = newCrowdSession(db.CrowdSession{Guild: channel.GuildID().String(), Channel: id, Original: initial, Current: initial, Peak: initial, Pending: -1})
	}
	next := s.CrowdSession
	next.Expires = now.Add(duration).Unix()
	if err := b.DB.SaveCrowd(next); err != nil {
		return "", err
	}
	s.CrowdSession = next
	b.crowds.Store(id, s)
	return fmt.Sprintf("Crowd control active until <t:%d:t>. Staff alerts only, with adaptive slowmode.", s.Expires), nil
}

func (s *crowdSession) status() string {
	mode := fmt.Sprintf("%ds", s.Current)
	if s.Manual {
		mode = "staff override"
	}
	return fmt.Sprintf("Slowmode %s, peak %ds. %d reviewed, %d pending, %d skipped, %d flagged. %d input tokens, $0.", mode, s.Peak, s.Reviewed, len(s.queue)+len(s.input)+s.inFlight, s.Missed, s.Flags, s.Tokens)
}

func (b *Bot) queueCrowdMessage(m *discord.Message, edited bool) {
	value, ok := b.crowds.Load(m.ChannelID.String())
	if !ok || automatedMessage(m) || m.Author.ID == 0 || snowflakeString(m.GuildID) != b.Config.DiscordGuildID {
		return
	}
	if _, command := crowdCommand(m.Content); command {
		return
	}
	s := value.(*crowdSession)
	event := crowdEvent{id: m.ID.String(), author: m.Author.ID.String(), at: time.Now(), count: !edited}
	if m.Member != nil && b.Client != nil && b.Client.Caches != nil {
		if channel, ok := b.Client.Caches.Channel(m.ChannelID); ok {
			member := *m.Member
			member.GuildID = *m.GuildID
			member.User = m.Author
			if b.Client.Caches.MemberPermissionsInChannel(channel, member).Has(discord.PermissionBypassSlowmode) {
				event.count = false
			}
		}
	}
	select {
	case s.input <- event:
	default:
		s.overflow.Add(1)
	}
}

func (s *crowdSession) drain(now time.Time) {
	s.Missed += int(s.overflow.Swap(0))
	for n := len(s.input); n > 0; n-- {
		e := <-s.input
		if e.count {
			s.recent = append(s.recent, e)
		}
		if slices.ContainsFunc(s.queue, func(q crowdEvent) bool { return q.id == e.id }) {
			continue
		}
		if len(s.queue) >= 500 {
			s.Missed++
			continue
		}
		s.queue = append(s.queue, e)
	}
	s.recent = slices.DeleteFunc(s.recent, func(e crowdEvent) bool { return now.Sub(e.at) >= time.Minute })
	if len(s.recent) > 1000 {
		s.recent = s.recent[len(s.recent)-1000:]
	}
}

func (s *crowdSession) target(now time.Time) int {
	authors := make(map[string]bool)
	burstAuthors := map[string]bool{}
	burst := 0
	for _, e := range s.recent {
		authors[e.author] = true
		if now.Sub(e.at) < 10*time.Second {
			burst++
			burstAuthors[e.author] = true
		}
	}
	if len(s.recent) > 20 {
		s.quietSince = time.Time{}
	} else if s.quietSince.IsZero() {
		s.quietSince = now
	}
	if now.Sub(s.lastChange) < 15*time.Second {
		return s.Current
	}
	steps := []int{5, 10, 15, 30, 60}
	if len(burstAuthors) >= 3 && burst >= 10 || len(authors) >= 3 && len(s.recent) >= 45 {
		target := 5
		switch {
		case burst >= 30 && len(burstAuthors) >= 8:
			target = 60
		case burst >= 22 || len(s.recent) >= 100:
			target = 30
		case burst >= 16 || len(s.recent) >= 75:
			target = 15
		case burst >= 12 || len(s.recent) >= 55:
			target = 10
		}
		return max(s.Current, target)
	}
	if !s.quietSince.IsZero() && now.Sub(s.quietSince) >= 2*time.Minute && s.Current > s.Original {
		next := s.Original
		for _, step := range steps {
			if step < s.Current {
				next = max(next, step)
			}
		}
		s.quietSince = now
		return next
	}
	return s.Current
}

func (b *Bot) setCrowdRate(s *crowdSession, target int) error {
	if s.Manual || target == s.Current && s.Pending < 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(b.lifecycle, 5*time.Second)
	defer cancel()
	id := snowflakeID(s.Channel)
	ch, err := b.Client.Rest.GetChannel(id, rest.WithCtx(ctx))
	if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownChannel) {
		s.Manual = true
		return nil
	}
	if err != nil {
		return err
	}
	channel, ok := ch.(discord.GuildMessageChannel)
	if !ok || channel.GuildID().String() != s.Guild {
		return fmt.Errorf("unexpected crowd channel")
	}
	live := channel.RateLimitPerUser()
	// A moderator changed slowmode. Relinquish ownership even at expiry.
	if live != s.Current && live != s.Pending {
		s.Manual = true
		s.Current = live
		s.Pending = -1
		return b.DB.SaveCrowd(s.CrowdSession)
	}
	if s.Pending >= 0 && s.Expires > time.Now().Unix() && live == s.Pending {
		target = live
	}
	if live != target {
		s.Pending = target
		if err := b.DB.SaveCrowd(s.CrowdSession); err != nil {
			return err
		}
		var update discord.ChannelUpdate = discord.GuildTextChannelUpdate{RateLimitPerUser: &target}
		if isThread(channel) {
			update = discord.GuildThreadUpdate{RateLimitPerUser: &target}
		}
		if _, err = b.Client.Rest.UpdateChannel(id, update, rest.WithCtx(ctx), rest.WithReason("Metrobot crowd control")); err != nil {
			return err
		}
	}
	s.Current = target
	s.Peak = max(s.Peak, target)
	s.Pending = -1
	s.lastChange = time.Now()
	return b.DB.SaveCrowd(s.CrowdSession)
}

func (b *Bot) endCrowd(s *crowdSession) error {
	if s.cancel != nil {
		s.cancel()
	}
	if err := b.setCrowdRate(s, s.Original); err != nil {
		return err
	}
	if err := b.DB.DeleteCrowd(s.Channel); err != nil {
		return err
	}
	b.crowds.Delete(s.Channel)
	s.drain(time.Now())
	s.Missed += len(s.queue) + s.inFlight
	s.queue = nil
	s.inFlight = 0
	b.crowdLog(s, "Crowd control ended", s.status(), 0)
	return nil
}

func (b *Bot) runCrowdControl() {
	defer b.crowdWorkers.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		b.crowds.Range(func(_, value any) bool {
			s := value.(*crowdSession)
			b.crowdMu.Lock()
			defer b.crowdMu.Unlock()
			if current, _ := b.crowds.Load(s.Channel); current != s {
				return true
			}
			now := time.Now()
			if s.Expires <= now.Unix() && now.Before(s.retryAt) {
				return true
			}
			if err := b.crowdTick(s, now); err != nil {
				b.Logger.Warn("crowd control update failed", zap.String("channel", s.Channel), zap.Error(err))
				s.retryAt = now.Add(15 * time.Second)
			}
			return b.lifecycle.Err() == nil
		})
		select {
		case <-b.lifecycle.Done():
			return
		case <-ticker.C:
		}
	}
}

func (b *Bot) crowdTick(s *crowdSession, now time.Time) error {
	if s.Expires <= now.Unix() {
		return b.endCrowd(s)
	}
	s.drain(now)
	b.reviewCrowd(s, now)
	if s.Missed > 0 && !s.gap {
		s.gap = true
		b.crowdLog(s, "Crowd review incomplete", "Some messages could not be reviewed. Check the channel and crowd control status.", 0)
	}
	if now.Before(s.retryAt) {
		return nil
	}
	return b.setCrowdRate(s, s.target(now))
}
