package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/disgoorg/disgo/discord"
	"go.uber.org/zap"
)

type garminAIContext struct {
	userID         string
	requestID      string
	replyID        string
	guildID        string
	channelID      string
	messages       []cmd.GarminAIMessage
	expiresAt      time.Time
	ambientUntil   time.Time
	unanswered     bool
	pendingSources []string
}

const (
	// Keep the legacy marker so summaries and omission notes stay out of support evidence.
	garminAIConversationSummaryName  = "conversation_summary"
	garminAIConversationWindow       = 12
	garminAIConversationOmissionNote = "Earlier messages were omitted. Use read_channel_history to fetch them if needed."
	garminAIPendingSourceMax         = 40
	garminAIImageMessageWindow       = 4
)

func (b *Bot) garminAIContinuation(m *discord.Message, prompt string) ([]cmd.GarminAIMessage, bool) {
	userMessage := b.garminAIUserMessage(m, prompt)
	if b.garminAI == nil || !garminAIMessageHasInput(userMessage) || !garminAIReferenceInScope(m) {
		return nil, false
	}

	referenceID := ""
	if m.MessageReference != nil {
		referenceID = snowflakeString(m.MessageReference.MessageID)
	} else if m.ReferencedMessage != nil {
		referenceID = m.ReferencedMessage.ID.String()
	}
	if referenceID == "" {
		return nil, false
	}

	messages, ok := b.garminAIHistory(m, referenceID, false)
	if !ok {
		return nil, false
	}

	messages = append(messages, userMessage)
	return messages, true
}

func (b *Bot) garminAITriggeredConversation(m *discord.Message, prompt string) []cmd.GarminAIMessage {
	if messages, ok := b.garminAIContinuation(m, prompt); ok {
		return messages
	}
	userMessage := b.garminAIUserMessage(m, prompt)
	messages, _ := b.garminAIHistory(m, "", false)
	return append(messages, userMessage)
}

func garminAIConversationParticipants(messages []cmd.GarminAIMessage) []string {
	seen := make(map[string]struct{})
	var participants []string
	for _, message := range messages {
		name := message.Name
		if userID, ok := strings.CutPrefix(name, "discord_"); !ok || userID == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		participants = append(participants, name)
	}
	return participants
}

func boundGarminAIConversation(messages []cmd.GarminAIMessage) []cmd.GarminAIMessage {
	retained := make([]cmd.GarminAIMessage, 0, len(messages))
	omitted := false
	for _, message := range messages {
		if message.Name == garminAIConversationSummaryName {
			omitted = true
			continue
		}
		retained = append(retained, message)
	}
	start := max(0, len(retained)-garminAIConversationWindow)
	for start < len(retained) && retained[start].Role != "user" {
		start++
	}
	omitted = omitted || start > 0
	window := copyGarminAIMessages(retained[start:])
	if omitted {
		window = append([]cmd.GarminAIMessage{{Role: "assistant", Name: garminAIConversationSummaryName, Content: garminAIConversationOmissionNote}}, window...)
	}
	return window
}

func (b *Bot) garminAIHistory(m *discord.Message, referenceID string, ambientOnly bool) ([]cmd.GarminAIMessage, bool) {
	if m == nil || m.Author.ID == 0 {
		return nil, false
	}
	now := time.Now()
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	if referenceID != "" {
		if !b.garminMessageVisibleLocked(m.ChannelID.String(), referenceID) {
			return nil, false
		}
		if context, ok := b.garminAIContexts[referenceID]; ok {
			if m.ID != 0 && snowflakeID(context.requestID) > m.ID {
				return nil, false
			}
			if !now.Before(context.expiresAt) {
				delete(b.garminAIContexts, referenceID)
				return nil, false
			}
			if context.guildID == snowflakeString(m.GuildID) && context.channelID == m.ChannelID.String() && b.garminContextVisibleLocked(context) {
				return copyGarminAIMessages(context.messages), true
			}
		}
		return nil, false
	}
	key := garminAIUserContextKey(m)
	if context, ok := b.garminAIUserContexts[key]; ok {
		if m.ID != 0 && snowflakeID(context.requestID) > m.ID {
			return nil, false
		}
		if !now.Before(context.expiresAt) {
			delete(b.garminAIUserContexts, key)
			return nil, false
		}
		if b.garminContextVisibleLocked(context) && (!ambientOnly || now.Before(context.ambientUntil)) {
			messages := copyGarminAIMessages(context.messages)
			if context.unanswered && context.requestID == m.ID.String() && len(messages) > 0 {
				messages = messages[:len(messages)-1]
			}
			return messages, len(messages) > 0
		}
	}
	return nil, false
}

func (b *Bot) garminContextVisibleLocked(retained garminAIContext) bool {
	for _, id := range append([]string{retained.requestID, retained.replyID}, retained.pendingSources...) {
		if id != "" && !b.garminMessageVisibleLocked(retained.channelID, id) {
			return false
		}
	}
	return true
}

// shortcut: pending-question sources are tracked; general summary erasure still needs full lineage.
func (b *Bot) forgetDeletedGarminContexts(channelID, messageID string) {
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	for id, retained := range b.garminAIContexts {
		if retained.channelID == channelID && (retained.requestID == messageID || retained.replyID == messageID || slices.Contains(retained.pendingSources, messageID)) {
			delete(b.garminAIContexts, id)
		}
	}
	for key, retained := range b.garminAIUserContexts {
		if retained.channelID == channelID && (retained.requestID == messageID || retained.replyID == messageID || slices.Contains(retained.pendingSources, messageID)) {
			delete(b.garminAIUserContexts, key)
			delete(b.garminAIAmbientBusy, key)
		} else if retained.channelID == channelID && snowflakeID(messageID) > snowflakeID(retained.replyID) {
			// Removing intervening chatter must not reopen an ambient exchange.
			retained.ambientUntil = time.Time{}
			b.garminAIUserContexts[key] = retained
			delete(b.garminAIAmbientBusy, key)
		}
	}
	for id, parent := range b.garminAIParents[channelID] {
		if parent.requestID == messageID || parent.replyID == messageID || slices.Contains(parent.pendingSources, messageID) {
			if cancel := b.garminAIRequests[channelID][id]; cancel != nil {
				cancel()
			}
		}
	}
}

func garminAIUserContextKey(m *discord.Message) string {
	if m == nil || m.Author.ID == 0 {
		return ""
	}
	return snowflakeString(m.GuildID) + "\x00" + m.ChannelID.String() + "\x00" + m.Author.ID.String()
}

func (b *Bot) resetGarminContext(channelID, messageID string) error {
	cutoffID, err := strconv.ParseUint(messageID, 10, 64)
	if err != nil || cutoffID == 0 {
		return fmt.Errorf("invalid Garmin context cutoff")
	}
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	previous, loaded := b.garminContextCutoffs[channelID]
	if !loaded && b.DB != nil {
		previous, err = b.DB.GetGarminContextCutoff(channelID)
		if err != nil {
			return err
		}
	}
	if previous != "" && cutoffID <= uint64(snowflakeID(previous)) {
		return nil
	}
	if b.DB != nil {
		if err := b.DB.SetGarminContextCutoff(channelID, messageID); err != nil {
			return err
		}
	}
	if b.garminContextCutoffs == nil {
		b.garminContextCutoffs = make(map[string]string)
	}
	b.garminContextCutoffs[channelID] = messageID
	for key, context := range b.garminAIContexts {
		if context.channelID == channelID {
			delete(b.garminAIContexts, key)
		}
	}
	for key, context := range b.garminAIUserContexts {
		if context.channelID == channelID {
			delete(b.garminAIUserContexts, key)
		}
	}
	keyPart := "\x00" + channelID + "\x00"
	for key := range b.garminAIAmbientBusy {
		if strings.Contains(key, keyPart) {
			delete(b.garminAIAmbientBusy, key)
		}
	}
	for _, cancel := range b.garminAIRequests[channelID] {
		cancel()
	}
	// Keep cancelled registrations until their owners exit, so stale cleanup cannot remove a retry.
	return nil
}

func (b *Bot) garminMessageVisible(channelID, messageID string) bool {
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	return b.garminMessageVisibleLocked(channelID, messageID)
}

func (b *Bot) garminMessageVisibleLocked(channelID, messageID string) bool {
	if parent, ok := b.garminAIParents[channelID][messageID]; ok {
		for _, id := range append([]string{parent.requestID, parent.replyID}, parent.pendingSources...) {
			if time.Now().Before(b.garminDeletedMessages[channelID+"\x00"+id]) {
				return false
			}
		}
	}
	if expiry := b.garminDeletedMessages[channelID+"\x00"+messageID]; time.Now().Before(expiry) {
		return false
	}
	cutoff, loaded := b.garminContextCutoffs[channelID]
	if !loaded {
		if b.DB == nil {
			return true
		}
		var err error
		cutoff, err = b.DB.GetGarminContextCutoff(channelID)
		if err != nil {
			if b.Logger != nil {
				b.Logger.Error("failed to load Garmin context cutoff", zap.String("channel", channelID), zap.Error(err))
			}
			return false
		}
		if b.garminContextCutoffs == nil {
			b.garminContextCutoffs = make(map[string]string)
		}
		b.garminContextCutoffs[channelID] = cutoff
	}
	if cutoff == "" {
		return true
	}
	messageSnowflake, messageErr := strconv.ParseUint(messageID, 10, 64)
	cutoffSnowflake, cutoffErr := strconv.ParseUint(cutoff, 10, 64)
	if messageErr != nil || cutoffErr != nil || messageSnowflake <= cutoffSnowflake {
		return false
	}
	if parent, ok := b.garminAIParents[channelID][messageID]; ok {
		for _, id := range append([]string{parent.requestID, parent.replyID}, parent.pendingSources...) {
			if id != "" && uint64(snowflakeID(id)) <= cutoffSnowflake {
				return false
			}
		}
	}
	return true
}

func (b *Bot) registerGarminAIRequest(m *discord.Message, cancel context.CancelFunc) bool {
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	if !b.garminMessageVisibleLocked(m.ChannelID.String(), m.ID.String()) {
		return false
	}
	if b.garminAIRequests == nil {
		b.garminAIRequests = make(map[string]map[string]context.CancelFunc)
	}
	if b.garminAIRequests[m.ChannelID.String()][m.ID.String()] != nil {
		return false
	}
	now := time.Now()
	for _, retained := range b.garminAIContexts {
		if retained.requestID == m.ID.String() && snowflakeID(retained.replyID) > m.ID && retained.channelID == m.ChannelID.String() && retained.guildID == snowflakeString(m.GuildID) && now.Before(retained.expiresAt) {
			return false
		}
	}
	if retained, ok := b.garminAIUserContexts[garminAIUserContextKey(m)]; ok && !retained.unanswered && retained.requestID == m.ID.String() && (retained.replyID == "" || snowflakeID(retained.replyID) > m.ID) && now.Before(retained.expiresAt) {
		return false
	}
	channelID := m.ChannelID.String()
	parent, ok := b.garminAIUserContexts[garminAIUserContextKey(m)]
	if m.MessageReference != nil {
		if referenced, found := b.garminAIContexts[snowflakeString(m.MessageReference.MessageID)]; found {
			parent, ok = referenced, true
		}
	} else if m.ReferencedMessage != nil {
		if referenced, found := b.garminAIContexts[m.ReferencedMessage.ID.String()]; found {
			parent, ok = referenced, true
		}
	}
	if ok && now.Before(parent.expiresAt) && parent.guildID == snowflakeString(m.GuildID) && parent.channelID == channelID && (m.ID == 0 || snowflakeID(parent.requestID) <= m.ID) {
		if !b.garminContextVisibleLocked(parent) {
			return false
		}
		if b.garminAIParents == nil {
			b.garminAIParents = make(map[string]map[string]garminAIContext)
		}
		if b.garminAIParents[channelID] == nil {
			b.garminAIParents[channelID] = make(map[string]garminAIContext)
		}
		parent.messages = nil
		b.garminAIParents[channelID][m.ID.String()] = parent
	}
	if b.garminAIRequests[channelID] == nil {
		b.garminAIRequests[channelID] = make(map[string]context.CancelFunc)
	}
	b.garminAIRequests[channelID][m.ID.String()] = cancel
	return true
}

func (b *Bot) unregisterGarminAIRequest(m *discord.Message) {
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	requests := b.garminAIRequests[m.ChannelID.String()]
	delete(requests, m.ID.String())
	delete(b.garminAIParents[m.ChannelID.String()], m.ID.String())
	if len(requests) == 0 {
		delete(b.garminAIRequests, m.ChannelID.String())
		delete(b.garminAIParents, m.ChannelID.String())
	}
}

func (b *Bot) rememberGarminAIContext(messageID string, m *discord.Message, messages []cmd.GarminAIMessage) {
	b.storeGarminAIContext(messageID, m, messages)
}

func (b *Bot) rememberGarminAIUserContext(m *discord.Message, messages []cmd.GarminAIMessage) {
	b.storeGarminAIContext("", m, messages)
}

// Retain the question after a rejected/failed answer without starting ambient replies.
func (b *Bot) rememberGarminAIUnansweredContext(m *discord.Message, messages []cmd.GarminAIMessage) []cmd.GarminAIMessage {
	key := garminAIUserContextKey(m)
	if key == "" || len(messages) == 0 {
		return messages
	}
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	if previous, ok := b.garminAIUserContexts[key]; ok && snowflakeID(previous.requestID) >= m.ID {
		return messages
	}
	sources := b.garminAIUserContexts[key].pendingSources
	if parent, ok := b.garminAIParents[m.ChannelID.String()][m.ID.String()]; ok {
		sources = parent.pendingSources
	}
	sources = append(slices.Clone(sources), m.ID.String())
	if len(sources) > garminAIPendingSourceMax {
		// Bound lineage by dropping the history whose sources would otherwise be forgotten.
		messages = messages[len(messages)-1:]
		sources = sources[len(sources)-1:]
	}
	b.storeGarminAIContextLocked("", m, messages, time.Now())
	if retained, ok := b.garminAIUserContexts[key]; ok && retained.requestID == m.ID.String() {
		retained.ambientUntil = time.Time{}
		retained.unanswered = true
		retained.pendingSources = sources
		b.garminAIUserContexts[key] = retained
	}
	return messages
}

func (b *Bot) clearGarminAIUnansweredContext(m *discord.Message) {
	key := garminAIUserContextKey(m)
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	if retained, ok := b.garminAIUserContexts[key]; ok && retained.unanswered && retained.requestID == m.ID.String() {
		delete(b.garminAIUserContexts, key)
	}
}

func (b *Bot) storeGarminAIContext(messageID string, m *discord.Message, messages []cmd.GarminAIMessage) {
	userKey := garminAIUserContextKey(m)
	if userKey == "" {
		return
	}

	now := time.Now()
	b.garminAIMu.Lock()
	defer b.garminAIMu.Unlock()
	b.storeGarminAIContextLocked(messageID, m, messages, now)
}

func (b *Bot) storeGarminAIContextLocked(messageID string, m *discord.Message, messages []cmd.GarminAIMessage, now time.Time) {
	userKey := garminAIUserContextKey(m)
	if userKey == "" || !b.garminMessageVisibleLocked(m.ChannelID.String(), m.ID.String()) {
		return
	}
	messages = boundGarminAIConversation(messages)
	if last := len(messages) - 1; last >= 0 && messages[last].Role == "assistant" && messageID != "" {
		messages[last].DiscordMessageID = messageID
	}
	for index := range messages {
		messages[index].Reasoning = ""
		messages[index].ReasoningContent = ""
		messages[index].ReasoningDetails = nil
		if index < len(messages)-garminAIImageMessageWindow {
			messages[index].Images = nil
		}
	}
	if b.garminAIContexts == nil {
		b.garminAIContexts = make(map[string]garminAIContext)
	}
	if b.garminAIUserContexts == nil {
		b.garminAIUserContexts = make(map[string]garminAIContext)
	}
	for id, context := range b.garminAIContexts {
		if !now.Before(context.expiresAt) {
			delete(b.garminAIContexts, id)
		}
	}
	for id, context := range b.garminAIUserContexts {
		if !now.Before(context.expiresAt) {
			delete(b.garminAIUserContexts, id)
		}
	}
	if messageID != "" {
		if _, exists := b.garminAIContexts[messageID]; !exists && len(b.garminAIContexts) >= garminAIContextMax {
			oldestID := ""
			var oldestExpiry time.Time
			for id, context := range b.garminAIContexts {
				if oldestID == "" || context.expiresAt.Before(oldestExpiry) {
					oldestID = id
					oldestExpiry = context.expiresAt
				}
			}
			delete(b.garminAIContexts, oldestID)
		}
	}
	if _, exists := b.garminAIUserContexts[userKey]; !exists && len(b.garminAIUserContexts) >= garminAIContextMax {
		oldestID := ""
		var oldestExpiry time.Time
		for id, context := range b.garminAIUserContexts {
			if oldestID == "" || context.expiresAt.Before(oldestExpiry) {
				oldestID = id
				oldestExpiry = context.expiresAt
			}
		}
		delete(b.garminAIUserContexts, oldestID)
	}
	previous := b.garminAIUserContexts[userKey]
	sources := previous.pendingSources
	if previous.requestID != m.ID.String() {
		if parent, ok := b.garminAIParents[m.ChannelID.String()][m.ID.String()]; ok {
			sources = parent.pendingSources
		} else if snowflakeID(previous.requestID) > m.ID {
			sources = nil
		}
	}
	if snowflakeID(previous.requestID) > m.ID && !slices.Contains(sources, m.ID.String()) {
		sources = append(slices.Clone(sources), m.ID.String())
		if len(sources) > garminAIPendingSourceMax {
			return
		}
	}
	context := garminAIContext{
		pendingSources: slices.Clone(sources),
		userID:         m.Author.ID.String(),
		requestID:      m.ID.String(),
		replyID:        messageID,
		guildID:        snowflakeString(m.GuildID),
		channelID:      m.ChannelID.String(),
		messages:       copyGarminAIMessages(messages),
		expiresAt:      now.Add(garminAIContextTTL),
		ambientUntil:   now.Add(garminAIAmbientTTL),
	}
	if messageID != "" {
		b.garminAIContexts[messageID] = context
	}
	if previous, ok := b.garminAIUserContexts[userKey]; !ok || snowflakeID(previous.requestID) <= m.ID {
		b.garminAIUserContexts[userKey] = context
	}
}

func copyGarminAIMessages(messages []cmd.GarminAIMessage) []cmd.GarminAIMessage {
	copied := append([]cmd.GarminAIMessage(nil), messages...)
	for index := range copied {
		copied[index].Images = append([]string(nil), copied[index].Images...)
		copied[index].ToolCalls = append([]cmd.GarminAIToolCall(nil), copied[index].ToolCalls...)
		copied[index].ReasoningDetails = append(json.RawMessage(nil), copied[index].ReasoningDetails...)
	}
	return copied
}
