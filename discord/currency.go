package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"go.uber.org/zap"
)

const currencyCacheKey = "currency:usd"

var (
	currencyPattern = regexp.MustCompile(`(?i)^([+-]?(?:[0-9]+(?:[.,][0-9]+)?|[.,][0-9]+))\s*([a-z][a-z0-9]{1,9}|[0-9][a-z][a-z0-9]{0,8})$`)
	currencyHTTP    = &http.Client{Timeout: 5 * time.Second}
)

type currencyRates struct {
	Date string             `json:"date"`
	USD  map[string]float64 `json:"usd"`
}

func (b *Bot) handleCurrencyConversion(s *bot.Client, m *discord.Message, content string) bool {
	match := currencyPattern.FindStringSubmatch(content)
	if match == nil {
		return false
	}
	amount, err := strconv.ParseFloat(strings.ReplaceAll(match[1], ",", "."), 64)
	if err != nil {
		b.kudosText(s, m, "That amount is too large to convert.")
		return true
	}
	rates, err := b.loadCurrencyRates()
	if err != nil {
		b.Logger.Warn("currency rates unavailable", zap.Error(err))
		b.kudosText(s, m, "Couldn't fetch exchange rates. Try again later.")
		return true
	}
	code := strings.ToLower(match[2])
	rate, ok := rates.USD[code]
	if !ok {
		b.kudosText(s, m, "Unknown or unsupported currency code: "+strings.ToUpper(code)+".")
		return true
	}
	usd := amount / rate
	eur := usd * rates.USD["eur"]
	if math.IsInf(usd, 0) || math.IsInf(eur, 0) {
		b.kudosText(s, m, "That amount is too large to convert.")
		return true
	}
	b.kudosText(s, m, fmt.Sprintf("%s %s ≈ %.2f USD · %.2f EUR\n-# Daily rates · %s",
		strconv.FormatFloat(amount, 'f', -1, 64), strings.ToUpper(code), usd, eur, rates.Date))
	return true
}

func (b *Bot) loadCurrencyRates() (currencyRates, error) {
	b.currencyMu.Lock()
	defer b.currencyMu.Unlock()
	if body, ok, err := b.DB.GetGSMArenaCache(currencyCacheKey, time.Hour); err == nil && ok {
		if rates, err := decodeCurrencyRates(body); err == nil {
			return rates, nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var lastErr error
	for _, endpoint := range []string{
		"https://cdn.jsdelivr.net/npm/@fawazahmed0/currency-api@latest/v1/currencies/usd.min.json",
		"https://latest.currency-api.pages.dev/v1/currencies/usd.min.json",
	} {
		body, err := fetchCurrencyRates(ctx, endpoint)
		if err != nil {
			lastErr = err
			continue
		}
		rates, err := decodeCurrencyRates(body)
		if err != nil {
			lastErr = err
			continue
		}
		if err := b.DB.SetGSMArenaCache(currencyCacheKey, body); err != nil {
			b.Logger.Warn("failed to cache currency rates", zap.Error(err))
		}
		return rates, nil
	}
	return currencyRates{}, lastErr
}

func fetchCurrencyRates(ctx context.Context, endpoint string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	response, err := currencyHTTP.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("currency API status %d", response.StatusCode)
	}
	return io.ReadAll(io.LimitReader(response.Body, 256*1024))
}

func decodeCurrencyRates(body []byte) (currencyRates, error) {
	var rates currencyRates
	if err := json.Unmarshal(body, &rates); err != nil {
		return rates, err
	}
	if _, err := time.Parse("2006-01-02", rates.Date); err != nil {
		return rates, fmt.Errorf("invalid currency rate date: %w", err)
	}
	if rates.USD["usd"] != 1 || rates.USD["eur"] <= 0 {
		return rates, fmt.Errorf("missing USD or EUR rates")
	}
	for code, rate := range rates.USD {
		if rate <= 0 || math.IsInf(rate, 0) || math.IsNaN(rate) {
			return rates, fmt.Errorf("invalid rate for %s", code)
		}
	}
	return rates, nil
}
