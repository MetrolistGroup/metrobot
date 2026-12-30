package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MetrolistGroup/metrobot/cmd"
	"github.com/MetrolistGroup/metrobot/db"
	"github.com/disgoorg/disgo/discord"
)

func TestCrowdSlowmode(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct{ count, users, want int }{{30, 1, 0}, {9, 4, 0}, {10, 4, 5}, {12, 4, 10}, {16, 4, 15}, {22, 5, 30}, {30, 8, 60}} {
		s := newCrowdSession(db.CrowdSession{})
		for i := range tc.count {
			s.recent = append(s.recent, crowdEvent{at: now, author: fmt.Sprint(i % tc.users)})
		}
		if got := s.target(now); got != tc.want {
			t.Errorf("%+v got %d", tc, got)
		}
	}
	s := newCrowdSession(db.CrowdSession{Original: 7, Current: 15})
	if s.target(now) != 15 || s.target(now.Add(2*time.Minute)) != 10 {
		t.Fatal("expected a single step after two quiet minutes")
	}
	s.Current = 10
	if s.target(now.Add(4*time.Minute)) != 7 {
		t.Fatal("lost original floor")
	}
}

func TestCrowdControlLifecycle(t *testing.T) {
	b, c, _ := newSupportDecisionTestBot(t)
	b.lifecycle = t.Context()
	b.Client = c
	b.Config.Discord.Logging.CaseChannelID = "77"
	b.crowdDecisions = cmd.NewDecisionsClient(nil, cmd.DeciderModel)
	c.Caches.SetSelfUser(discord.OAuth2User{User: discord.User{ID: snowflakeID(testBotUserID)}})
	a := testModerationAuthority()
	a.members[testBotUserID] = []string{testAdminRoleID}
	a.members["99"] = []string{testAdminRoleID}
	cacheTestGuild(c, testGuild{RestGuild: discord.RestGuild{Guild: discord.Guild{ID: 12, OwnerID: 99}, Roles: []discord.Role{{ID: 12, Permissions: discord.PermissionViewChannel}, {ID: 71, Permissions: discord.PermissionAdministrator}}}})
	rate := 3
	c.Rest = testREST(&http.Client{Transport: garminRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if resp, ok := a.response(r); ok {
			return resp, nil
		}
		body := `{"id":"123","channel_id":"5"}`
		switch r.Method + " " + r.URL.Path {
		case "PATCH /api/v10/channels/5":
			var change struct {
				Rate *int `json:"rate_limit_per_user"`
			}
			if err := json.NewDecoder(r.Body).Decode(&change); err != nil || change.Rate == nil {
				t.Fatal("invalid update")
			}
			rate = *change.Rate
			fallthrough
		case "GET /api/v10/channels/5":
			body = fmt.Sprintf(`{"id":"5","type":0,"guild_id":"12","rate_limit_per_user":%d}`, rate)
		case "POST /api/v10/channels/5/messages", "POST /api/v10/channels/77/messages":
		default:
			t.Errorf("unexpected Discord action %s %s", r.Method, r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})})
	m := supportTestMessage(100)
	m.ChannelID = 5
	m.Content = "OK Garmin crowd control 30 minutes"
	b.onMessageCreate(c, m)
	if b.crowdActive("5") {
		t.Fatal("ordinary member could activate")
	}
	m.Author.ID = 99
	b.onMessageCreate(c, m)
	v, ok := b.crowds.Load("5")
	if !ok {
		t.Fatal("owner failed to activate")
	}
	s := v.(*crowdSession)
	if err := b.setCrowdRate(s, 15); err != nil || rate != 15 {
		t.Fatalf("rate %d: %v", rate, err)
	}
	m.Content = "okay garmin crowd control 1 hour"
	b.onMessageCreate(c, m)
	saved, err := b.DB.CrowdSessions("12")
	if err != nil || len(saved) != 1 || saved[0].Original != 3 || saved[0].Expires < time.Now().Unix()+3590 {
		t.Fatalf("renewal: %+v %v", saved, err)
	}
	restored := newCrowdSession(saved[0])
	b.crowds.Store("5", restored)
	if err := b.crowdTick(restored, time.Unix(restored.Expires, 0)); err != nil || rate != 3 || b.crowdActive("5") {
		t.Fatalf("expiry: %v rate=%d", err, rate)
	}
	b.onMessageCreate(c, m)
	v, _ = b.crowds.Load("5")
	s = v.(*crowdSession)
	if err := b.setCrowdRate(s, 10); err != nil {
		t.Fatal(err)
	}
	rate = 45
	m.Content = "ok garmin crowd control off"
	b.onMessageCreate(c, m)
	if rate != 45 || b.crowdActive("5") {
		t.Fatal("manual override lost")
	}
}

func TestCrowdReview(t *testing.T) {
	b, c, sent := newSupportDecisionTestBot(t)
	b.lifecycle = t.Context()
	b.Client = c
	b.Config.Discord.Logging.CaseChannelID = "77"
	now := time.Now()
	s := newCrowdSession(db.CrowdSession{Guild: "12", Channel: garminAppSupportID, Expires: now.Unix() + 600, Pending: -1})
	b.crowds.Store(s.Channel, s)
	parent := supportTestMessage(100)
	b.rememberMessageForLogs(c, parent)
	for i := range 3 {
		m := supportTestMessage(101 + i)
		m.Content = "identical spam"
		m.Author.ID = 43
		m.ReferencedMessage = parent
		m.Author.Bot = i == 2
		b.rememberMessageForLogs(c, m)
		b.queueCrowdMessage(m, false)
	}
	s.drain(now)
	req, r := b.crowdBatch(s)
	lines := req.State.([]crowdLine)
	if len(req.Questions) != 1 || len(lines) != 2 || lines[1].Reply != lines[0].Label || len(r.labels) != 2 || lines[1].Copies == 0 {
		t.Fatalf("batch %+v", req)
	}
	n := 123
	a := cmd.DecisionAnswer{Type: "choice", Choice: "spam", Probabilities: map[string]*float64{}}
	for name := range crowdCategories {
		p := 0.0
		if name == "spam" {
			p = 1
		}
		a.Probabilities[name] = &p
	}
	r.response = &cmd.DecisionResponse{Answers: map[string]cmd.DecisionAnswer{lines[1].Label: a}, Model: cmd.DeciderModel, Usage: &cmd.DecisionUsage{InputTokens: &n, OutputTokens: &n}}
	if !r.response.ValidFor(req) {
		t.Fatal("invalid fixture")
	}
	b.applyCrowdResult(s, r, now)
	if s.Reviewed != 2 || s.Flags != 2 || sent.count() != 1 {
		t.Fatalf("reviewed=%d flags=%d posts=%d", s.Reviewed, s.Flags, sent.count())
	}
	var alert discord.MessageCreate
	if err := json.Unmarshal([]byte(sent.bodies[0]), &alert); err != nil || len(alert.Embeds) != 1 || alert.AllowedMentions == nil || len(alert.AllowedMentions.Parse) != 0 || alert.Flags&discord.MessageFlagSuppressNotifications == 0 || !strings.Contains(alert.Embeds[0].Description, "/101") || strings.Contains(sent.bodies[0], "identical spam") {
		t.Fatalf("unexpected staff alert %s", sent.bodies[0])
	}
	if err := b.resetGarminContext(s.Channel, "104"); err != nil {
		t.Fatal(err)
	}
	b.applyCrowdResult(s, r, now)
	if s.Missed != 2 || sent.count() != 1 {
		t.Fatal("stale review survived reset")
	}
}

func TestCrowdBudget(t *testing.T) {
	b, _, _ := newSupportDecisionTestBot(t)
	now := time.Now()
	for i := range 61 {
		ok, err := b.DB.ReserveCrowdBatch(now)
		if err != nil || ok != (i < 60) {
			t.Fatalf("batch %d: %v %v", i, ok, err)
		}
	}
	if ok, err := b.DB.ReserveCrowdBatch(now.Add(30 * time.Minute)); !ok || err != nil {
		t.Fatal(ok, err)
	}
}

func TestCrowdWorkerAndEditedEvidence(t *testing.T) {
	b, c, sent := newSupportDecisionTestBot(t)
	b.lifecycle = t.Context()
	b.Client = c
	b.Config.Discord.Logging.CaseChannelID = "77"
	now := time.Now()
	s := newCrowdSession(db.CrowdSession{Guild: "12", Channel: garminAppSupportID, Expires: now.Unix() + 600, Pending: -1})
	b.crowds.Store(s.Channel, s)
	b.crowdDecisions = supportDecisionTestFunc(func(ctx context.Context, request cmd.DecisionRequest) (*cmd.DecisionResponse, error) {
		if len(request.Questions) != 25 {
			t.Errorf("want 25 decisions, got %d", len(request.Questions))
		}
		return nil, context.DeadlineExceeded
	})
	for i := range 25 {
		m := supportTestMessage(200 + i)
		m.Content = fmt.Sprintf("line %d", i)
		b.rememberMessageForLogs(c, m)
		b.queueCrowdMessage(m, false)
	}
	if err := b.crowdTick(s, now); err != nil || s.inFlight != 25 {
		t.Fatalf("dispatch: %v / %d", err, s.inFlight)
	}
	b.crowdWorkers.Wait()
	if err := b.crowdTick(s, now); err != nil || s.Missed != 25 || s.Reviewed != 0 || sent.count() != 1 {
		t.Fatalf("coverage: %v / %+v", err, s.CrowdSession)
	}
	m := supportTestMessage(200)
	m.Content = "edited"
	b.rememberMessageForLogs(c, m)
	b.queueCrowdMessage(m, true)
	s.drain(now)
	if len(s.recent) != 25 || len(s.queue) != 1 {
		t.Fatal("edit changed traffic or missed review")
	}
	req, _ := b.crowdBatch(s)
	if req.State.([]crowdLine)[0].Text != "edited" {
		t.Fatal("review saw stale text")
	}
}
