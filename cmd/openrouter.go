package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/MetrolistGroup/metrobot/config"
)

const (
	openRouterEndpoint      = "https://openrouter.ai/api/v1/chat/completions"
	openRouterDefaultModel  = config.DefaultOpenRouterModel
	openRouterPreviousQwen  = "qwen/qwen3.7-flash"
	openRouterOlderQwen     = "qwen/qwen3.8-flash"
	openRouterPreviousModel = "openai/gpt-5.4-nano"
	openRouterOlderModel    = "openai/gpt-5-mini"
	openRouterLegacyDefault = "upstage/solar-pro4"
	openRouterBrokenDefault = "ibm-granite/granite-4.1-8b"
)

// The cheapest GLM endpoints with working prompt caching. OpenRouter still falls back to other
// providers. Spreading calls by price alone moved between providers and lost the cache.
var openRouterDefaultProviders = []string{"fireworks/spot/flex", "fireworks/flex"}

type OpenRouterClient struct {
	*chatCompletionClient
}

func NewOpenRouterClient(keys []string, model string) *OpenRouterClient {
	return newOpenRouterClient(keys, model, openRouterEndpoint, &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	})
}

func newOpenRouterClient(keys []string, model, endpoint string, httpClient *http.Client) *OpenRouterClient {
	model = strings.TrimSpace(model)
	useDefaultRoute := model == "" || model == openRouterDefaultModel || model == openRouterPreviousQwen || model == openRouterOlderQwen || model == openRouterPreviousModel || model == openRouterOlderModel || model == openRouterLegacyDefault || model == openRouterBrokenDefault
	if useDefaultRoute {
		model = openRouterDefaultModel
	}
	baseModel, _, _ := strings.Cut(model, ":")
	client := newChatCompletionClient(
		keys,
		endpoint,
		model,
		"OpenRouter",
		map[string]string{
			"HTTP-Referer":       "https://github.com/MetrolistGroup/metrobot",
			"X-OpenRouter-Title": "Metrobot",
		},
		func(request *chatCompletionRequest) {
			request.Provider = &chatProviderPreferences{
				DataCollection:    "deny",
				RequireParameters: true,
				Sort: chatProviderSort{
					By:        "latency",
					Partition: "none",
				},
			}
			if strings.HasSuffix(model, ":floor") {
				request.Provider.Sort.By = "price"
			}
			if baseModel == "z-ai/glm-5.3-flash" {
				// GLM rejects reasoning.enabled=false, including tool follow-ups and OCR.
				effort := "low"
				if request.ReasoningEffort != "" {
					effort = request.ReasoningEffort
				}
				request.Reasoning = &chatReasoning{Effort: effort}
			} else if request.DisableReasoning {
				disabled := false
				request.Reasoning = &chatReasoning{Enabled: &disabled}
			} else if request.ReasoningEffort != "" {
				request.Reasoning = &chatReasoning{Effort: request.ReasoningEffort}
			}
			if model == openRouterDefaultModel {
				request.Provider.Order = slices.Clone(openRouterDefaultProviders)
				request.SessionID = openRouterCacheSession(request)
			}
			if openRouterExplicitCacheModel(model) && len(request.Messages) > 0 {
				request.Messages[0].Cache = true
			}
		},
		httpClient,
	)
	client.rerouteRequest = func(request *chatCompletionRequest) bool {
		if request.Provider == nil || len(request.Provider.Order) == 0 {
			return false
		}
		request.Provider.Order = nil
		request.Provider.Sort.By = "latency"
		request.SessionID = ""
		return true
	}
	return &OpenRouterClient{client}
}

// openRouterCacheSession groups every request with the same static prompt on one provider cache.
// It hashes only the shared system prompt, so it never identifies a user or conversation.
func openRouterCacheSession(request *chatCompletionRequest) string {
	if len(request.Messages) == 0 || request.Messages[0].Role != "system" {
		return ""
	}
	sum := sha256.Sum256([]byte(request.Model + "\x00" + request.Messages[0].Content))
	return "metrobot-" + hex.EncodeToString(sum[:8])
}

// shortcut: automatic hints cover documented explicit-cache models only; extend when OpenRouter documents more.
func openRouterExplicitCacheModel(model string) bool {
	if strings.HasPrefix(model, "anthropic/claude-") {
		return true
	}
	switch model {
	case "deepseek/deepseek-v3.2", "qwen/qwen3-max", "qwen/qwen-plus", "qwen/qwen3.6-plus", "qwen/qwen3-coder-plus", "qwen/qwen3-coder-flash":
		return true
	default:
		return false
	}
}
