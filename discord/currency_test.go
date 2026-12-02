package discord

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/MetrolistGroup/metrobot/db"
	"go.uber.org/zap"
)

const testCurrencyRates = `{"date":"2026-12-02","usd":{"usd":1,"eur":0.92,"pln":4,"gbp":0.8,"jpy":150,"kwd":0.3,"btc":0.00002,"usdt":1,"1inch":2}}`

func TestCurrencyRatesFallbackAndCache(t *testing.T) {
	for _, test := range []struct {
		name, primary, fallback string
		status                  int
		wantRequests            int
		wantErr                 bool
	}{
		{"primary", testCurrencyRates, "", 200, 1, false},
		{"HTTP failure", "unavailable", testCurrencyRates, 503, 2, false},
		{"transport failure", "", testCurrencyRates, 0, 2, false},
		{"bad JSON", "not JSON", testCurrencyRates, 200, 2, false},
		{"missing rates", `{"date":"2026-12-02","usd":{"usd":1}}`, testCurrencyRates, 200, 2, false},
		{"wrong base", strings.Replace(testCurrencyRates, `"usd":1`, `"usd":2`, 1), testCurrencyRates, 200, 2, false},
		{"invalid date", strings.Replace(testCurrencyRates, "2026-12-02", "unknown", 1), testCurrencyRates, 200, 2, false},
		{"zero rate", strings.Replace(testCurrencyRates, `"pln":4`, `"pln":0`, 1), testCurrencyRates, 200, 2, false},
		{"negative rate", strings.Replace(testCurrencyRates, `"pln":4`, `"pln":-4`, 1), testCurrencyRates, 200, 2, false},
		{"overflow rate", strings.Replace(testCurrencyRates, `"pln":4`, `"pln":1e999`, 1), testCurrencyRates, 200, 2, false},
		{"oversized response", strings.Repeat(" ", 256*1024) + testCurrencyRates, testCurrencyRates, 200, 2, false},
		{"both endpoints fail", "unavailable", "bad JSON", 503, 2, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			database, err := db.Open(filepath.Join(t.TempDir(), "bot.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			if err := database.SetGSMArenaCache(currencyCacheKey, []byte("broken cache")); err != nil {
				t.Fatal(err)
			}
			b := &Bot{DB: database, Logger: zap.NewNop()}
			requests := 0
			original := currencyHTTP
			t.Cleanup(func() { currencyHTTP = original })
			currencyHTTP = &http.Client{Transport: garminRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.Method != http.MethodGet || r.URL.RawQuery != "" {
					t.Errorf("unexpected currency request: %s %s", r.Method, r.URL)
				}
				status, body := test.status, test.primary
				if r.URL.Host == "latest.currency-api.pages.dev" {
					status, body = http.StatusOK, test.fallback
				} else if r.URL.Host != "cdn.jsdelivr.net" {
					t.Errorf("unexpected currency host: %s", r.URL.Host)
				}
				if status == 0 {
					return nil, fmt.Errorf("connection failed")
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			for attempt := range 2 {
				rates, err := b.loadCurrencyRates()
				if (err != nil) != test.wantErr {
					t.Fatalf("loadCurrencyRates() error = %v", err)
				}
				if err == nil && (rates.USD["pln"] != 4 || rates.Date != "2026-12-02") {
					t.Fatalf("unexpected rates: %+v", rates)
				}
				wantRequests := test.wantRequests
				if test.wantErr {
					wantRequests *= attempt + 1
				}
				if requests != wantRequests {
					t.Fatalf("requests = %d, want %d", requests, wantRequests)
				}
			}
		})
	}
}

func TestCurrencyRatesConcurrentCacheMiss(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "bot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	b := &Bot{DB: database, Logger: zap.NewNop()}
	var requests atomic.Int32
	original := currencyHTTP
	t.Cleanup(func() { currencyHTTP = original })
	currencyHTTP = &http.Client{Transport: garminRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(testCurrencyRates)), Header: make(http.Header)}, nil
	})}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := b.loadCurrencyRates(); err != nil {
				t.Errorf("loadCurrencyRates() error = %v", err)
			}
		})
	}
	wg.Wait()
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
}
