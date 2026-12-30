package discord

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/MetrolistGroup/metrobot/config"
	"github.com/MetrolistGroup/metrobot/db"
	"github.com/MetrolistGroup/metrobot/firecrawl"
	gh "github.com/MetrolistGroup/metrobot/github"
	"github.com/MetrolistGroup/metrobot/gsmarena"
	"github.com/MetrolistGroup/metrobot/nanoreview"
	"github.com/MetrolistGroup/metrobot/technicalcity"
	"github.com/disgoorg/disgo"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/omit"
	"go.uber.org/zap"
)

type Bot struct {
	crowds               sync.Map // channel ID to *crowdSession
	crowdMu              sync.Mutex
	crowdDecisions       cmd.Decisions
	crowdWorkers         sync.WaitGroup
	Client               *bot.Client
	Config               *config.Config
	DB                   *db.DB
	Logger               *zap.Logger
	Notes                *cmd.NotesHandler
	Version              *cmd.VersionHandler
	Actions              *cmd.ActionsHandler
	Moderation           *cmd.ModerationHandler
	Warn                 *cmd.WarnHandler
	Ping                 *cmd.PingHandler
	Case                 *cmd.CaseHandler
	garminAI             cmd.GarminAI
	garminMemory         *cmd.GarminMemory
	garminGitHub         *gh.AssistantClient
	garminFirecrawl      *firecrawl.Client
	gsmarena             *gsmarena.Client
	nanoreview           *nanoreview.Client
	technicalCity        *technicalcity.Client
	garminAIMu           sync.Mutex
	garminAILastUsed     map[string]time.Time
	garminAIContexts     map[string]garminAIContext
	garminAIUserContexts map[string]garminAIContext
	garminContextCutoffs map[string]string
	garminAIRequests     map[string]map[string]context.CancelFunc
	garminAIParents      map[string]map[string]garminAIContext
	garminAIAmbientBusy  map[string]uint64
	garminAIAmbientSeq   uint64
	garminAISlots        chan struct{}
	messageLogMu         sync.Mutex
	messageLogCache      map[string][]cachedLogMessage
	webhookMu            sync.Mutex
	nukeBusy             atomic.Bool
	blackjackMu          sync.Mutex
	blackjackGames       map[string]*blackjackGame
	kudMu                sync.Mutex
	kudGames             map[string]*kudGame
	crashInputMu         sync.Mutex
	crashInputs          []*crashInput
	cooldownMu           sync.Mutex
	cooldowns            map[string]time.Time
	kudRecent            map[string][]time.Time // Stake times in the last kudBurstWindow, for burst slowdowns.
	reminderMu           sync.Mutex
	reminderTimers       map[int64]*time.Timer
	wolframKey           atomic.Uint64
	currencyMu           sync.Mutex
	ready                chan struct{}
	readyOnce            sync.Once
	stopOnce             sync.Once
	lifecycle            context.Context
	cancelLifecycle      context.CancelFunc

	garminDecisions       cmd.Decisions
	supportMu             sync.Mutex
	supportNotesMu        sync.Mutex
	supportSlots          chan struct{}
	supportSeen           map[string]supportRequestState
	supportSessions       map[string]time.Time
	supportHandoffs       map[string]time.Time
	garminDeletedMessages map[string]time.Time
}

func New(cfg *config.Config, database *db.DB, logger *zap.Logger,
	notes *cmd.NotesHandler, version *cmd.VersionHandler, actions *cmd.ActionsHandler,
	moderation *cmd.ModerationHandler, warn *cmd.WarnHandler, ping *cmd.PingHandler,
	cases *cmd.CaseHandler,
) (*Bot, error) {
	cfg.ApplyDefaults()
	if snowflakeID(cfg.Discord.GuildID) == 0 {
		return nil, fmt.Errorf("invalid Discord guild ID")
	}
	lifecycle, cancelLifecycle := context.WithCancel(context.Background())
	b := &Bot{
		Config:               cfg,
		DB:                   database,
		Logger:               logger.With(zap.String("platform", "discord")),
		Notes:                notes,
		Version:              version,
		Actions:              actions,
		Moderation:           moderation,
		Warn:                 warn,
		Ping:                 ping,
		Case:                 cases,
		gsmarena:             gsmarena.New(database),
		nanoreview:           nanoreview.New(database),
		technicalCity:        technicalcity.New(database),
		garminAILastUsed:     make(map[string]time.Time),
		garminAIContexts:     make(map[string]garminAIContext),
		garminAIUserContexts: make(map[string]garminAIContext),
		garminContextCutoffs: make(map[string]string),
		garminAIRequests:     make(map[string]map[string]context.CancelFunc),
		garminAIAmbientBusy:  make(map[string]uint64),
		messageLogCache:      make(map[string][]cachedLogMessage),
		reminderTimers:       make(map[int64]*time.Timer),
		ready:                make(chan struct{}),
		lifecycle:            lifecycle,
		cancelLifecycle:      cancelLifecycle,
	}
	session, err := disgo.New(cfg.Discord.Token,
		bot.WithEventManagerConfigOpts(bot.WithGatewayHandlers(b.gatewayHandlers())),
		bot.WithGatewayConfigOpts(
			gateway.WithIntents(gateway.IntentGuilds|gateway.IntentGuildMessages|gateway.IntentGuildMembers|gateway.IntentGuildModeration|gateway.IntentGuildMessageReactions|gateway.IntentMessageContent),
			gateway.WithEnableRawEvents(true),
			gateway.WithPresenceOpts(
				gateway.WithOnlineStatus(discord.OnlineStatusOnline),
				gateway.WithCustomActivity("Keeping Metrolist on track 🎵"),
			),
		),
		// Message content is kept only in the bounded, filtered audit cache.
		bot.WithCacheConfigOpts(cache.WithCaches(cache.FlagGuilds|cache.FlagChannels|cache.FlagRoles|cache.FlagMembers|cache.FlagEmojis)),
		bot.WithMemberChunkingFilter(bot.MemberChunkingFilterAll),
	)
	if err != nil {
		cancelLifecycle()
		return nil, fmt.Errorf("creating Discord client: %w", err)
	}
	b.Client = session
	if len(cfg.OpenRouterAPIKeys) > 0 {
		b.crowdDecisions = cmd.NewDecisionsClient(cfg.OpenRouterAPIKeys, cmd.DeciderModel)
		b.garminAI = cmd.NewOpenRouterClient(cfg.OpenRouterAPIKeys, cfg.OpenRouterModel)
		if cfg.OpenRouterDecisionModel != "" {
			if cfg.OpenRouterDecisionModel == cmd.DeciderModel {
				b.garminDecisions = b.crowdDecisions
			} else {
				b.garminDecisions = cmd.NewDecisionsClient(cfg.OpenRouterAPIKeys, cfg.OpenRouterDecisionModel)
			}
			b.supportSlots = make(chan struct{}, 2)
		}
	}
	if b.garminAI != nil {
		memoryPath := cfg.GarminMemoryFile
		if memoryPath == "" {
			memoryPath = cmd.GarminMemoryFile
		}
		memory, err := cmd.NewGarminMemory(memoryPath)
		if err != nil && cfg.GarminMemoryFile == "" {
			memory, err = cmd.NewGarminMemory("/data/" + cmd.GarminMemoryFile)
		}
		if err != nil {
			cancelLifecycle()
			session.Close(context.Background())
			return nil, fmt.Errorf("initializing Metrobot memory: %w", err)
		}
		b.garminMemory = memory
		b.garminGitHub = gh.NewAssistantClient(cfg.GitHubToken, cfg.GitHubOwner, cfg.GitHubRepo)
		if len(cfg.FirecrawlAPIKeys) > 0 {
			b.garminFirecrawl = firecrawl.NewClient(cfg.FirecrawlAPIKeys)
		}
		b.garminAISlots = make(chan struct{}, 3)
	}

	// Set up Discord case logger if log channel is configured
	if cfg.DiscordLogChannel != "" {
		caseLogger := NewDiscordCaseLogger(session, cfg.DiscordLogChannel, b.Logger)
		cases.CaseLogger = caseLogger
	}

	b.installListeners()

	return b, nil
}

func (b *Bot) Start() error {
	if b.DB != nil {
		if err := b.DB.RecoverKud(); err != nil {
			return fmt.Errorf("recovering Kud escrow: %w", err)
		}
		sessions, err := b.DB.CrowdSessions(b.Config.DiscordGuildID)
		if err != nil {
			return fmt.Errorf("loading crowd control: %w", err)
		}
		for _, s := range sessions {
			b.crowds.Store(s.Channel, newCrowdSession(s))
		}
		go b.drainKudHourly()
	}
	ctx, cancel := context.WithTimeout(b.lifecycle, 30*time.Second)
	defer cancel()
	if err := b.Client.OpenGateway(ctx); err != nil {
		b.Stop()
		return fmt.Errorf("opening Discord connection: %w", err)
	}
	select {
	case <-b.ready:
	case <-ctx.Done():
		b.Stop()
		return fmt.Errorf("waiting for Discord READY: %w", ctx.Err())
	}
	if b.DB != nil {
		b.crowdWorkers.Add(1)
		go b.runCrowdControl()
	}
	user, _ := b.Client.Caches.SelfUser()
	b.Logger.Info("discord bot connected", zap.String("user", user.Username), zap.String("guild", b.Config.DiscordGuildID))
	if err := b.registerCommands(); err != nil {
		b.Stop()
		return fmt.Errorf("registering slash commands: %w", err)
	}
	return nil
}

func (b *Bot) Stop() {
	b.stopOnce.Do(func() {
		b.Logger.Info("shutting down discord bot")
		b.cancelLifecycle()
		b.crowdWorkers.Wait()
		b.kudMu.Lock()
		for _, game := range b.kudGames {
			if game.timer != nil {
				game.timer.Stop()
			}
		}
		b.kudGames = nil
		b.kudMu.Unlock()
		b.blackjackMu.Lock()
		for _, game := range b.blackjackGames {
			if game.timer != nil {
				game.timer.Stop()
			}
		}
		b.blackjackMu.Unlock()
		// Stopped timers leave their rows in the database; they are restored on the next start.
		b.reminderMu.Lock()
		for _, timer := range b.reminderTimers {
			timer.Stop()
		}
		b.reminderTimers = nil
		b.reminderMu.Unlock()
		b.garminAIMu.Lock()
		for _, requests := range b.garminAIRequests {
			for _, cancel := range requests {
				cancel()
			}
		}
		b.garminAIMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		b.Client.Close(ctx)
	})
}

func (b *Bot) registerCommands() error {
	commands := applicationCommands()
	for index, command := range commands {
		slash, ok := command.(discord.SlashCommandCreate)
		if !ok || slash.Name == "notes" {
			continue
		}
		action := slash.Name
		switch action {
		case "addnote", "editnote", "renamenote", "delnote":
			action = "notes"
		}
		if permission, ok := discordActionPermissions[action]; ok {
			slash.DefaultMemberPermissions = omit.New(&permission)
			commands[index] = slash
		}
	}

	if _, err := b.Client.Rest.SetGuildCommands(b.Client.ApplicationID, snowflakeID(b.Config.DiscordGuildID), commands); err != nil {
		return fmt.Errorf("registering slash commands: %w", err)
	}

	b.Logger.Info("registered slash commands", zap.Int("count", len(commands)))
	return nil
}

type DiscordBanner struct {
	session *bot.Client
	guildID string
	logger  *zap.Logger
}

func (d *DiscordBanner) Platform() string { return "discord" }
func (d *DiscordBanner) ChatID() string   { return d.guildID }

func (d *DiscordBanner) Ban(userID, reason string) error {
	return d.session.Rest.AddBan(snowflakeID(d.guildID), snowflakeID(userID), 0, rest.WithReason(reason))
}

func (d *DiscordBanner) BanAndDeleteMessages(userID, reason string) error {
	return d.session.Rest.AddBan(snowflakeID(d.guildID), snowflakeID(userID), 7*24*time.Hour, rest.WithReason(reason))
}

// Unban treats an already-lifted ban as done so expiry does not retry forever.
func (d *DiscordBanner) Unban(userID string) error {
	err := d.session.Rest.DeleteBan(snowflakeID(d.guildID), snowflakeID(userID))
	if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownBan) {
		return nil
	}
	return err
}

func (d *DiscordBanner) Kick(userID, reason string) error {
	return d.session.Rest.RemoveMember(snowflakeID(d.guildID), snowflakeID(userID), rest.WithReason(reason))
}

func (d *DiscordBanner) Restrict(userID string, untilDate int64) error {
	timeoutUntil := time.Unix(untilDate, 0)
	return updateTimeout(d.session, snowflakeID(d.guildID), snowflakeID(userID), &timeoutUntil)
}

// Unrestrict treats a member who left as done; their timeout cannot outlive
// them in a way the bot can lift, so expiry does not retry forever.
func (d *DiscordBanner) Unrestrict(userID string) error {
	err := updateTimeout(d.session, snowflakeID(d.guildID), snowflakeID(userID), nil)
	if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownMember) {
		return nil
	}
	return err
}

func (d *DiscordBanner) SetNickname(userID, nickname string) error {
	return updateNickname(d.session, snowflakeID(d.guildID), snowflakeID(userID), nickname)
}

func (d *DiscordBanner) DMUser(userID, message string) error {
	return dmUser(d.session, userID, message)
}

// member reads the gateway cache before REST, which queues per route.
func (d *DiscordBanner) member(userID string) (*discord.Member, error) {
	if d.session.Caches != nil {
		if member, ok := d.session.Caches.Member(snowflakeID(d.guildID), snowflakeID(userID)); ok {
			return &member, nil
		}
	}
	return d.session.Rest.GetMember(snowflakeID(d.guildID), snowflakeID(userID))
}

func (d *DiscordBanner) GetDisplayName(userID string) (string, error) {
	member, err := d.member(userID)
	if err != nil {
		// If the user is not found (left the guild, etc.), treat it as
		// "no display name" instead of a hard error so moderation flows
		// like dehoist can continue gracefully.
		if isDiscordNotFound(err) {
			return "", nil
		}
		return "", err
	}

	// 1) Server-specific display name (nickname)
	if value(member.Nick) != "" {
		return value(member.Nick), nil
	}

	// 2) Global display name
	if value(member.User.GlobalName) != "" {
		return value(member.User.GlobalName), nil
	}

	// 3) Fallback: username (when no display names are set)
	return member.User.Username, nil
}

func (d *DiscordBanner) GetUsername(userID string) (string, error) {
	member, err := d.member(userID)
	if err != nil {
		if isDiscordNotFound(err) {
			return "", nil
		}
		return "", err
	}

	return member.User.Username, nil
}

func (d *DiscordBanner) GetAllMembers() ([]cmd.MemberInfo, error) {
	var all []cmd.MemberInfo
	var afterID string

	for {
		members, err := d.session.Rest.GetMembers(snowflakeID(d.guildID), 1000, snowflakeID(afterID))
		if err != nil {
			return nil, err
		}
		if len(members) == 0 {
			break
		}

		for _, m := range members {
			originalName := value(m.User.GlobalName)
			if originalName == "" {
				originalName = m.User.Username
			}
			displayName := originalName
			if value(m.Nick) != "" {
				displayName = value(m.Nick)
			}

			all = append(all, cmd.MemberInfo{
				UserID:       m.User.ID.String(),
				Username:     m.User.Username,
				DisplayName:  displayName,
				OriginalName: originalName,
				Nickname:     value(m.Nick),
				IsBot:        m.User.Bot,
			})
		}

		afterID = members[len(members)-1].User.ID.String()
		if len(members) < 1000 {
			break
		}
	}

	return all, nil
}

func (b *Bot) newBanner() *DiscordBanner {
	return b.bannerFor(b.Client)
}

// bannerFor binds moderation and permission checks to the event's client.
func (b *Bot) bannerFor(s *bot.Client) *DiscordBanner {
	guildID := ""
	if b.Config != nil {
		guildID = b.Config.DiscordGuildID
	}
	return &DiscordBanner{session: s, guildID: guildID, logger: b.Logger}
}

// NewBanner creates a new DiscordBanner for external use
func (b *Bot) NewBanner() *DiscordBanner {
	return b.newBanner()
}
