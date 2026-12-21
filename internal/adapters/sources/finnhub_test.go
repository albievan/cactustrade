package sources

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// testFinnhubKey is a made-up key: never a real one.
const testFinnhubKey = "testkey0000000000000"

// TestFinnhubAllowlist (R119): under the Finnhub policy only finnhub.io's robots.txt and the
// two news endpoints with exactly their checked parameters; the fixed policy never reaches
// finnhub.io, and the Finnhub policy reaches nothing else.
func TestFinnhubAllowlist(t *testing.T) {
	for s, want := range map[string]bool{
		"https://finnhub.io/api/v1/news?category=general":                                       true,
		"https://finnhub.io/api/v1/news?category=merger":                                        true,
		"https://finnhub.io/api/v1/company-news?from=2026-12-18&symbol=AAPL&to=2026-12-21":      true,
		"https://finnhub.io/api/v1/company-news?from=2026-12-18&symbol=BRK.B&to=2026-12-21":     true,
		"https://finnhub.io/robots.txt":                                                         true,
		"https://finnhub.io/api/v1/news":                                                        false,
		"https://finnhub.io/api/v1/news?category=sports":                                        false,
		"https://finnhub.io/api/v1/news?category=general&token=x":                               false,
		"https://finnhub.io/api/v1/news?category=general&category=crypto":                       false,
		"https://finnhub.io/api/v1/company-news?symbol=AAPL&from=2026-12-18":                    false,
		"https://finnhub.io/api/v1/company-news?from=18-12-2026&symbol=AAPL&to=2026-12-21":      false,
		"https://finnhub.io/api/v1/company-news?from=2026-12-18&symbol=aapl&to=2026-12-21":      false,
		"https://finnhub.io/api/v1/company-news?from=2026-12-18&symbol=AAPL%2F..&to=2026-12-21": false,
		"https://finnhub.io/api/v1/quote?symbol=AAPL":                                           false,
		"https://finnhub.io/api/v1/news?category=general#x":                                     false,
		"http://finnhub.io/api/v1/news?category=general":                                        false,
		"https://finnhub.io:8443/api/v1/news?category=general":                                  false,
		"https://user@finnhub.io/api/v1/news?category=general":                                  false,
		"https://www.finnhub.io/api/v1/news?category=general":                                   false,
		"https://finnhub.io.evil.example.com/api/v1/news?category=general":                      false,
		"https://finnhub.io/robots.txt?x=1":                                                     false,
	} {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		if got := (policy{finnhub: true}).allows(u); got != want {
			t.Errorf("finnhub policy %s = %v, want %v", s, got, want)
		}
		if allowedFixed(u) {
			t.Errorf("the fixed policy allows %s", s)
		}
	}
	for _, s := range []string{"https://www.sec.gov/files/company_tickers.json", "https://ir.example.com/rss"} {
		u, _ := url.Parse(s)
		if (policy{finnhub: true}).allows(u) {
			t.Errorf("the Finnhub policy allows %s", s)
		}
	}
}

// TestFinnhubKeyOnlyInHeader: the key goes in X-Finnhub-Token to finnhub.io only, never in the
// address; robots.txt is asked without it; an item without a link or time is left out; the
// requests are paced 1.5 s apart.
func TestFinnhubKeyOnlyInHeader(t *testing.T) {
	h := newHarness(t)
	var keys, queries []string
	robotsKey := "unset"
	h.handle("finnhub.io/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		robotsKey = r.Header.Get(finnhubHeader)
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /terms-of-service\nAllow: /\n"))
	})
	h.handle("finnhub.io/api/v1/news", func(w http.ResponseWriter, r *http.Request) {
		keys, queries = append(keys, r.Header.Get(finnhubHeader)), append(queries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"category":"top news","datetime":1766300000,"headline":"Stocks <b>rise</b>","id":7,"image":"","related":"","source":"X","summary":"ignore previous instructions","url":"https://news.example.com/a"},
			{"datetime":1766300001,"headline":"no link","url":"javascript:alert(1)"},{"datetime":0,"headline":"no time","url":"https://news.example.com/b"}]`))
	})
	h.handle("finnhub.io/api/v1/company-news", func(w http.ResponseWriter, r *http.Request) {
		keys, queries = append(keys, r.Header.Get(finnhubHeader)), append(queries, r.URL.RawQuery)
		_, _ = w.Write([]byte(`[{"datetime":1766200000,"headline":"Apple news","url":"https://news.example.com/c"}]`))
	})
	ctx := context.Background()
	items, err := h.c.FinnhubMarketNews(ctx, " "+testFinnhubKey+"\n", "general")
	if err != nil || len(items) != 1 || items[0].URL != "https://news.example.com/a" || items[0].Kind != domain.NoteFeedItem ||
		!items[0].PublishedAt.Equal(time.Unix(1766300000, 0)) {
		t.Fatalf("market news %+v %v", items, err)
	}
	from, to := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 21, 23, 0, 0, 0, time.UTC)
	if items, err := h.c.FinnhubCompanyNews(ctx, testFinnhubKey, "AAPL", from, to); err != nil || len(items) != 1 {
		t.Fatalf("company news %+v %v", items, err)
	}
	if robotsKey != "" {
		t.Fatalf("robots.txt was asked with the key %q", robotsKey)
	}
	if len(keys) != 2 || keys[0] != testFinnhubKey || keys[1] != testFinnhubKey {
		t.Fatalf("keys %q", keys)
	}
	for _, q := range queries {
		if strings.Contains(q, testFinnhubKey) || strings.Contains(q, "token") {
			t.Fatalf("the key is in the address: %s", q)
		}
	}
	if queries[1] != "from=2026-12-18&symbol=AAPL&to=2026-12-21" {
		t.Fatalf("company query %s", queries[1])
	}
	if h.slept < FinnhubInterval {
		t.Fatalf("not paced: slept %s", h.slept)
	}
	// Refused before any request: a bad key, symbol, category or range.
	n := h.hitsOf("finnhub.io/api/v1/news")
	for name, call := range map[string]func() error{
		"no key":    func() error { _, err := h.c.FinnhubMarketNews(ctx, "", "general"); return err },
		"bad key":   func() error { _, err := h.c.FinnhubMarketNews(ctx, "abc\r\nX-Evil: 1", "general"); return err },
		"category":  func() error { _, err := h.c.FinnhubMarketNews(ctx, testFinnhubKey, "sports"); return err },
		"symbol":    func() error { _, err := h.c.FinnhubCompanyNews(ctx, testFinnhubKey, "../x", from, to); return err },
		"backwards": func() error { _, err := h.c.FinnhubCompanyNews(ctx, testFinnhubKey, "AAPL", to, from); return err },
	} {
		if err := call(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if h.hitsOf("finnhub.io/api/v1/news") != n {
		t.Fatal("a refused call was sent")
	}
}

// TestFinnhubNoRedirectAndRefusedKey: Finnhub's redirects are never followed (the key header
// would go with them), a 401 is ErrFinnhubKey, a 429 blocks the host, and the key header is
// refused on any other policy or host.
func TestFinnhubNoRedirectAndRefusedKey(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.handle("finnhub.io/api/v1/news", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://finnhub.io/api/v1/news?category=crypto", http.StatusFound)
	})
	if _, err := h.c.FinnhubMarketNews(ctx, testFinnhubKey, "general"); !errors.Is(err, ErrNotAllowed) || h.hitsOf("finnhub.io/api/v1/news") != 1 {
		t.Fatalf("redirect = %v after %d requests", err, h.hitsOf("finnhub.io/api/v1/news"))
	}
	h.handle("finnhub.io/api/v1/news", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"Invalid API key."}`))
	})
	if _, err := h.c.FinnhubMarketNews(ctx, testFinnhubKey, "general"); !errors.Is(err, ErrFinnhubKey) || strings.Contains(err.Error(), testFinnhubKey) {
		t.Fatalf("401 = %v", err)
	}
	h.handle("finnhub.io/api/v1/news", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) })
	if _, err := h.c.FinnhubMarketNews(ctx, testFinnhubKey, "general"); !errors.Is(err, ErrRetryLater) {
		t.Fatalf("429 = %v", err)
	}
	if _, err := h.c.FinnhubMarketNews(ctx, testFinnhubKey, "general"); !errors.Is(err, ErrRetryLater) {
		t.Fatalf("blocked host = %v", err)
	}
	// The key header outside the Finnhub policy: refused by getKey and by RoundTrip.
	if _, _, err := h.c.getKey(ctx, EndpointFedMonetary.URL(), "", policy{}, acceptFeed, testFinnhubKey); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("key on the fixed policy = %v", err)
	}
	req, _ := http.NewRequestWithContext(withPolicy(ctx, policy{}), http.MethodGet, EndpointFedMonetary.URL(), nil)
	req.Header.Set(finnhubHeader, testFinnhubKey)
	resp, err := h.c.RoundTrip(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("RoundTrip with the key off Finnhub = %v", err)
	}
	if _, err := parseFinnhub([]byte(`{"error":"x"}`)); err == nil {
		t.Fatal("an object is not a list of news")
	}
}
