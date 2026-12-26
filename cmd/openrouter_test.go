package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenRouterClientUsesCapableRouteByDefault(t *testing.T) {
	var request chatCompletionRequest
	var referer, title string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		referer = r.Header.Get("HTTP-Referer")
		title = r.Header.Get("X-OpenRouter-Title")
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decoding request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello"}}]}`))
	}))
	defer server.Close()

	client := newOpenRouterClient([]string{"key"}, "", server.URL, server.Client())
	if _, err := client.Ask(context.Background(), testGarminMessages("hi")); err != nil {
		t.Fatalf("Ask() error = %v", err)
	}

	if request.Model != "z-ai/glm-5.3-flash:floor" || len(request.Models) != 0 {
		t.Errorf("model route = (%q, %v), want %q", request.Model, request.Models, openRouterDefaultModel)
	}
	if request.Reasoning == nil || request.Reasoning.Enabled != nil || request.Reasoning.Effort != "low" || request.Reasoning.MaxTokens != 0 || request.Reasoning.Exclude || request.MaxTokens != GarminChatOutputTokens {
		t.Errorf("reasoning = %#v with %d output tokens, want low reasoning and the chat output cap", request.Reasoning, request.MaxTokens)
	}
	if !strings.HasPrefix(request.SessionID, "metrobot-") || !slices.Equal(request.Provider.Order, openRouterDefaultProviders) {
		t.Errorf("cache routing = session %q, order %v", request.SessionID, request.Provider.Order)
	}
	if len(request.Messages) == 0 || request.Messages[0].Cache {
		t.Errorf("undocumented model cache support was assumed: %#v", request.Messages)
	}
	if request.Provider == nil || request.Provider.ZDR || request.Provider.DataCollection != "deny" || !request.Provider.RequireParameters || request.Provider.Sort.By != "price" || request.Provider.Sort.Partition != "none" {
		t.Errorf("provider routing = %#v", request.Provider)
	}
	if referer != "https://github.com/MetrolistGroup/metrobot" || title != "Metrobot" {
		t.Errorf("OpenRouter attribution headers = (%q, %q)", referer, title)
	}
}

func TestOpenRouterClientPreservesReasoningOnlyResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","reasoning":"drafting a greeting"},"finish_reason":"length"}]}`))
	}))
	defer server.Close()

	client := newOpenRouterClient([]string{"key"}, "", server.URL, server.Client())
	completion, err := client.Complete(context.Background(), GarminAIRequest{Messages: testGarminMessages("hey!")})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if completion.Message.Content != "" || completion.Message.Reasoning != "drafting a greeting" {
		t.Fatalf("reasoning-only completion = %#v", completion)
	}
}

func TestOpenRouterClientMigratesLegacySolarDefault(t *testing.T) {
	var request chatCompletionRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decoding request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello"}}]}`))
	}))
	defer server.Close()

	client := newOpenRouterClient([]string{"key"}, openRouterLegacyDefault, server.URL, server.Client())
	if _, err := client.Ask(context.Background(), testGarminMessages("hi")); err != nil {
		t.Fatalf("Ask() error = %v", err)
	}
	if request.Model != openRouterDefaultModel || len(request.Models) != 0 {
		t.Fatalf("legacy model route = (%q, %v)", request.Model, request.Models)
	}
}

func TestOpenRouterClientMigratesBrokenGraniteDefault(t *testing.T) {
	var request chatCompletionRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decoding request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello"}}]}`))
	}))
	defer server.Close()

	client := newOpenRouterClient([]string{"key"}, openRouterBrokenDefault, server.URL, server.Client())
	if _, err := client.Ask(context.Background(), testGarminMessages("hi")); err != nil {
		t.Fatalf("Ask() error = %v", err)
	}
	if request.Model != openRouterDefaultModel || request.Provider == nil || request.Provider.ZDR || request.Provider.DataCollection != "deny" {
		t.Fatalf("broken default migration = model %q, provider %#v", request.Model, request.Provider)
	}
}

func TestOpenRouterClientMigratesPreviousQwenDefault(t *testing.T) {
	var request chatCompletionRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decoding request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello"}}]}`))
	}))
	defer server.Close()

	for _, model := range []string{openRouterPreviousQwen, openRouterOlderQwen, openRouterPreviousModel, openRouterOlderModel, openRouterDefaultModel} {
		client := newOpenRouterClient([]string{"key"}, model, server.URL, server.Client())
		if _, err := client.Ask(context.Background(), testGarminMessages("hi")); err != nil {
			t.Fatalf("Ask() error = %v", err)
		}
		if request.Model != openRouterDefaultModel || request.Reasoning == nil || request.Reasoning.Enabled != nil || request.Reasoning.Effort != "low" || request.Reasoning.MaxTokens != 0 || request.Reasoning.Exclude {
			t.Fatalf("previous default %s migration = model %q, reasoning %#v", model, request.Model, request.Reasoning)
		}
	}
}

func TestOpenRouterClientSupportsConfiguredModel(t *testing.T) {
	var request chatCompletionRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decoding request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello"}}]}`))
	}))
	defer server.Close()

	client := newOpenRouterClient([]string{"key"}, "openai/gpt-4.1-mini", server.URL, server.Client())
	if _, err := client.Ask(context.Background(), testGarminMessages("hi")); err != nil {
		t.Fatalf("Ask() error = %v", err)
	}
	if request.Model != "openai/gpt-4.1-mini" || len(request.Models) != 0 {
		t.Errorf("model route = (%q, %v), want configured model", request.Model, request.Models)
	}
	if request.Reasoning != nil {
		t.Errorf("reasoning = %#v, want model default", request.Reasoning)
	}
	if request.Provider == nil || request.Provider.DataCollection != "deny" || !request.Provider.RequireParameters || request.Provider.Sort.By != "latency" {
		t.Errorf("configured model lost privacy/tool requirements: %#v", request.Provider)
	}
	if request.SessionID != "" || request.Messages[0].Cache {
		t.Error("configured model inherited an undocumented session/cache policy")
	}
}

func TestOpenRouterClientRotatesAndFailsOverKeys(t *testing.T) {
	var authorizations []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorizations = append(authorizations, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if len(authorizations) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"fallback"}}]}`))
	}))
	defer server.Close()

	client := newOpenRouterClient([]string{"limited", "available"}, "", server.URL, server.Client())
	client.rateLimitDelay = 0
	answer, err := client.Ask(context.Background(), testGarminMessages("hi"))
	if err != nil {
		t.Fatalf("Ask() error = %v", err)
	}
	if answer != "fallback" {
		t.Fatalf("Ask() = %q, want fallback", answer)
	}
	want := []string{"Bearer limited", "Bearer available"}
	if !reflect.DeepEqual(authorizations, want) {
		t.Fatalf("authorizations = %v, want %v", authorizations, want)
	}
}

func TestOpenRouterClientCacheCapabilitiesAndCustomPrompts(t *testing.T) {
	for _, test := range []struct {
		model, prompt string
		cache         bool
	}{
		{model: "anthropic/claude-sonnet-4", cache: true},
		{model: "qwen/qwen3-coder-flash", cache: true},
		{model: "qwen/qwen3.5-flash-02-23"},
		{model: openRouterDefaultModel},
		{model: "openai/gpt-4.1-mini"},
		{model: "vendor/unknown"},
		{model: "anthropic/claude-sonnet-4", prompt: "private custom instructions"},
	} {
		t.Run(test.model+"/"+test.prompt, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request chatCompletionRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				if request.Messages[0].Cache != test.cache || request.Messages[1].Cache || (request.SessionID != "") != (test.model == openRouterDefaultModel) {
					t.Errorf("unexpected automatic caching or session %q", request.SessionID)
				}
				// Explicit caller breakpoints are preserved, never spread to neighboring messages.
				if !request.Messages[2].Cache || request.Messages[2].Content != " caller prefix " {
					t.Errorf("caller breakpoint lost: %#v", request.Messages)
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
			}))
			defer server.Close()
			client := newOpenRouterClient([]string{"key"}, test.model, server.URL, server.Client())
			_, err := client.Complete(context.Background(), GarminAIRequest{SystemPrompt: test.prompt, Context: "private profile", Messages: []GarminAIMessage{{Role: "user", Content: " caller prefix ", Cache: true}}})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOpenRouterClientUsesSupportedReasoningMode(t *testing.T) {
	for _, test := range []struct {
		model     string
		mandatory bool
	}{
		{openRouterDefaultModel, true},
		{"z-ai/glm-5.3-flash", true},
		{"z-ai/glm-5.3-flash:nitro", true},
		{"openai/gpt-4.1-mini", false},
	} {
		t.Run(test.model, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request chatCompletionRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				if test.mandatory {
					if request.Reasoning == nil || request.Reasoning.Enabled != nil || request.Reasoning.Effort != "low" {
						t.Error("mandatory-reasoning model must keep low reasoning for tool follow-ups and OCR")
					}
				} else if request.Reasoning == nil || request.Reasoning.Enabled == nil || *request.Reasoning.Enabled || request.Reasoning.Effort != "" {
					t.Error("explicit reasoning disable was ignored")
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
			}))
			defer server.Close()
			client := newOpenRouterClient([]string{"key"}, test.model, server.URL, server.Client())
			if _, err := client.Complete(context.Background(), GarminAIRequest{DisableReasoning: true, Messages: testGarminMessages("hi")}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOpenRouterClientDoesNotFollowRedirects(t *testing.T) {
	var leaked atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := NewOpenRouterClient([]string{"key"}, "")
	client.endpoint = server.URL
	if _, err := client.Ask(context.Background(), testGarminMessages("private conversation")); err == nil || leaked.Load() {
		t.Fatalf("redirect followed: %v", err)
	}
}

func TestOpenRouterClientRetriesRateLimitThreeTimes(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	defer server.Close()

	client := newOpenRouterClient([]string{"key"}, "", server.URL, server.Client())
	client.rateLimitDelay = time.Millisecond
	_, err := client.Ask(context.Background(), testGarminMessages("hi"))
	if err == nil || requests != 4 {
		t.Fatalf("Ask() error = %v after %d requests, want initial request plus 3 retries", err, requests)
	}
}

func TestOpenRouterExplicitOutputBudgetsKeepGLMLowReasoning(t *testing.T) {
	var request chatCompletionRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer server.Close()
	client := newOpenRouterClient([]string{"key"}, "", server.URL, server.Client())
	for _, budget := range []int{GarminChatOutputTokens, GarminSupportOutputTokens, GarminTriageOutputTokens, GarminOCROutputTokens} {
		if _, err := client.Complete(context.Background(), GarminAIRequest{MaxOutputTokens: budget, DisableReasoning: true, Messages: testGarminMessages("hello")}); err != nil {
			t.Fatal(err)
		}
		if request.MaxTokens != budget || request.Reasoning == nil || request.Reasoning.Effort != "low" || request.Reasoning.Enabled != nil {
			t.Fatalf("GLM budget/reasoning=%+v", request)
		}
	}
}

func TestOpenRouterReasoningEffortOverride(t *testing.T) {
	var request chatCompletionRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request = chatCompletionRequest{}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer server.Close()
	for _, tc := range []struct {
		model   string
		disable bool
		want    string
	}{
		{"", true, "medium"}, // GLM cannot disable reasoning, so the effort still applies
		{"openai/gpt-5.4-mini-test", false, "medium"},
		{"openai/gpt-5.4-mini-test", true, ""}, // other models honor disabling
	} {
		client := newOpenRouterClient([]string{"key"}, tc.model, server.URL, server.Client())
		if _, err := client.Complete(context.Background(), GarminAIRequest{DisableReasoning: tc.disable, ReasoningEffort: "medium", Messages: testGarminMessages("hi")}); err != nil {
			t.Fatal(err)
		}
		if request.Reasoning == nil || request.Reasoning.Effort != tc.want {
			t.Fatalf("model %q disable=%v reasoning=%+v, want effort %q", tc.model, tc.disable, request.Reasoning, tc.want)
		}
	}
}

func TestOpenRouterCacheSessionIsSharedAndHoldsNoUserData(t *testing.T) {
	var requests []chatCompletionRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request chatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		requests = append(requests, request)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer server.Close()
	client := newOpenRouterClient([]string{"key"}, "", server.URL, server.Client())
	for _, input := range []GarminAIRequest{
		{SystemPrompt: "chat", Reference: "memory", Context: "ana", Messages: testGarminMessages("hi")},
		{SystemPrompt: "chat", Reference: "other memory", Context: "ben", Messages: testGarminMessages("bye")},
		{SystemPrompt: "support", Context: "ana", Messages: testGarminMessages("hi")},
	} {
		if _, err := client.Complete(context.Background(), input); err != nil {
			t.Fatal(err)
		}
	}
	if requests[0].SessionID != requests[1].SessionID {
		t.Error("the same prompt used two cache sessions")
	}
	if requests[0].SessionID == requests[2].SessionID {
		t.Error("different prompts shared one cache session")
	}
}

func TestOpenRouterReroutesStalledAndEmptyRepliesOnce(t *testing.T) {
	const good = `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`
	const empty = `{"choices":[{"message":{"role":"assistant","content":""}}]}`
	for _, test := range []struct {
		name   string
		stall  bool
		second string
		wantOK bool
	}{
		{name: "stalled", stall: true, second: good, wantOK: true},
		{name: "empty", second: good, wantOK: true},
		{name: "empty twice", second: empty},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests []chatCompletionRequest
			var keys []string
			client := newOpenRouterClient([]string{"first", "second"}, "", "https://example.com", &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
				var request chatCompletionRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				requests, keys = append(requests, request), append(keys, r.Header.Get("Authorization"))
				body := test.second
				if len(requests) == 1 {
					if test.stall {
						<-r.Context().Done()
						return nil, r.Context().Err()
					}
					body = empty
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
			})})
			client.attemptTimeout = 30 * time.Millisecond
			client.rateLimitDelay = 0
			answer, err := client.Ask(context.Background(), testGarminMessages("hi"))
			if (err == nil && answer == "ok") != test.wantOK || len(requests) != 2 {
				t.Fatalf("Ask() = %q, %v after %d requests", answer, err, len(requests))
			}
			if keys[0] != keys[1] {
				t.Error("a slow provider was blamed on the key")
			}
			first, second := requests[0], requests[1]
			if len(first.Provider.Order) == 0 || len(second.Provider.Order) != 0 || second.SessionID != "" || second.Provider.Sort.By != "latency" {
				t.Errorf("routes = %#v then %#v", first.Provider, second.Provider)
			}
			if second.Provider.DataCollection != "deny" || !second.Provider.RequireParameters {
				t.Error("the fallback route lost its privacy rules")
			}
		})
	}
}
