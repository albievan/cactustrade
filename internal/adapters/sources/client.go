package sources

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // America/New_York for BLS's schedule on any host

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// Limits (D80).
const (
	// MaxBody is the largest answer read (2 MiB); a larger one is refused.
	MaxBody = 2 << 20
	// RequestTimeout bounds one request, its redirects included.
	RequestTimeout = 15 * time.Second
	// HostInterval is the least time between two requests to one host (≤ 1 per second).
	HostInterval = time.Second
	// RobotsMaxAge is how long a host's robots.txt is used before it is read again.
	RobotsMaxAge = 24 * time.Hour
	// maxRedirects is how many redirects one request follows (each must stay on the list).
	maxRedirects = 3
	// defaultRetryAfter is the wait after a 429 or 503 without a Retry-After header;
	// maxRetryAfter caps any Retry-After.
	defaultRetryAfter = time.Minute
	maxRetryAfter     = time.Hour
	// maxRobots bounds a robots.txt (RFC 9309 §2.5: at least 500 KiB are parsed).
	maxRobots = 512 << 10
	// dialTimeout bounds one TCP connection.
	dialTimeout = 10 * time.Second
)

// Errors of the client. None of them carries the User-Agent or its contact.
var (
	ErrNotAllowed       = errors.New("sources: the address is not on the allowlist")
	ErrRobots           = errors.New("sources: robots.txt disallows it")
	ErrTooLarge         = errors.New("sources: the answer is larger than 2 MiB")
	ErrRetryLater       = errors.New("sources: the host asked to wait (Retry-After)")
	ErrNoContact        = errors.New("sources: EDGAR is not fetched without the contact for its User-Agent")
	ErrForbiddenAddress = errors.New("sources: the address is not on the public internet")
	ErrNotFeed          = errors.New("sources: the answer is not an RSS or Atom feed")
	ErrFinnhubKey       = errors.New("sources: Finnhub refused the API key (set a valid one)")
)

// finnhubHeader carries the owner's Finnhub key (R119): set only on a request to finnhub.io
// under the Finnhub policy, never in a URL, log or error.
const finnhubHeader = "X-Finnhub-Token"

// FinnhubInterval is the least time between two requests to finnhub.io (40 a minute: inside
// the free plan's limit, far inside the 30 a second of every plan).
const FinnhubInterval = 1500 * time.Millisecond

var _ ports.PublicSources = (*Client)(nil)

// Client fetches the public sources: GET only, only allowlisted addresses (a feed: only its
// own host), redirects checked against the same rule, every dialled address on the public
// internet (domain.PublicAddr, ForbiddenHost), at most one request per second per host,
// Retry-After honoured, robots.txt read once a day per host and honoured, 2 MiB and 15 s per
// request. It has no credential and no proxy (a proxy would hide the address checked).
type Client struct {
	version string
	hc      *http.Client
	base    *http.Transport
	now     func() time.Time
	sleep   func(context.Context, time.Duration) error
	ny      *time.Location

	mu    sync.Mutex
	hosts map[string]*hostState
	// robotsMu serialises reading a robots.txt, so a host's is read once.
	robotsMu sync.Mutex

	// lookup resolves a host name, dial connects (tests replace both); allowLoopback lets
	// tests reach their local server (never set outside tests).
	lookup        func(ctx context.Context, host string) ([]netip.Addr, error)
	dial          func(ctx context.Context, network, addr string) (net.Conn, error)
	allowLoopback bool
}

// hostState is one host's request pacing and robots rules.
type hostState struct {
	next, blockedUntil time.Time
	robots             robotsRules
	robotsAt           time.Time
}

// New builds the client. version goes into the User-Agent ("cactusTrade/<version>").
func New(version string) (*Client, error) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		return nil, fmt.Errorf("sources.New: %w", err)
	}
	c := &Client{
		version: version, now: time.Now, ny: ny, hosts: map[string]*hostState{},
		sleep: func(ctx context.Context, d time.Duration) error {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		},
		lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		dial: (&net.Dialer{Timeout: dialTimeout}).DialContext,
	}
	c.base = &http.Transport{
		Proxy:                 nil, // never a proxy: the dialled address is what is checked
		DialContext:           c.dialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: RequestTimeout,
		MaxIdleConnsPerHost:   1,
		IdleConnTimeout:       30 * time.Second,
	}
	c.hc = &http.Client{Transport: c, Timeout: RequestTimeout, CheckRedirect: c.checkRedirect}
	return c, nil
}

// policy says which addresses one request (and its redirects) may reach: the fixed
// allowlist, a feed's own host, or Finnhub's two endpoints (allowedFinnhub; no redirect).
type policy struct {
	feedHost string
	finnhub  bool
}

type policyKey struct{}

// robotsKey marks the context of a robots.txt request.
type robotsKey struct{}

func withPolicy(ctx context.Context, p policy) context.Context {
	return context.WithValue(ctx, policyKey{}, p)
}

func policyOf(ctx context.Context) (policy, bool) {
	p, ok := ctx.Value(policyKey{}).(policy)
	return p, ok
}

// allows reports whether the policy lets a request reach u.
func (p policy) allows(u *url.URL) bool {
	if p.finnhub {
		return allowedFinnhub(u)
	}
	if p.feedHost == "" {
		return allowedFixed(u)
	}
	port := u.Port()
	return u.Scheme == "https" && u.User == nil && (port == "" || port == "443") &&
		strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), p.feedHost)
}

// checkRedirect follows at most maxRedirects redirects, each to an address the request's
// policy allows; any other is refused (nothing is sent there).
func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return fmt.Errorf("sources: more than %d redirects: %w", maxRedirects, ErrNotAllowed)
	}
	p, ok := policyOf(req.Context())
	if !ok || !p.allows(req.URL) {
		return fmt.Errorf("sources: a redirect to %s: %w", req.URL.Host, ErrNotAllowed)
	}
	if p.finnhub { // the key header would follow a redirect: Finnhub's are never followed
		return fmt.Errorf("sources: a redirect from Finnhub: %w", ErrNotAllowed)
	}
	return nil
}

// RoundTrip sends one request: GET only, an allowed address, robots.txt honoured (for every
// path but robots.txt itself), the host's pace and Retry-After honoured. A 429 or 503
// blocks the host for its Retry-After.
func (c *Client) RoundTrip(req *http.Request) (*http.Response, error) {
	p, ok := policyOf(req.Context())
	switch {
	case req.Method != http.MethodGet:
		return nil, fmt.Errorf("sources: %s: only GET: %w", req.Method, ErrNotAllowed)
	case !ok || !p.allows(req.URL):
		return nil, fmt.Errorf("sources: %s: %w", req.URL.Host, ErrNotAllowed)
	case req.Header.Get(finnhubHeader) != "" && (!p.finnhub || req.URL.Host != HostFinnhub):
		return nil, fmt.Errorf("sources: the Finnhub key goes to %s only: %w", HostFinnhub, ErrNotAllowed)
	}
	host := strings.ToLower(req.URL.Host)
	// The owner's contact goes to EDGAR only (SEC requires it): every other request, a
	// robots.txt or a redirect included, carries the bare product name.
	if bare := c.userAgent(host, ""); !edgarHost(host) && req.Header.Get("User-Agent") != bare {
		req = req.Clone(req.Context())
		req.Header.Set("User-Agent", bare)
	}
	if _, reading := req.Context().Value(robotsKey{}).(bool); !reading && req.URL.Path != RobotsPath {
		rules, err := c.robotsFor(req.Context(), req.URL, req.Header.Get("User-Agent"))
		if err != nil {
			return nil, err
		}
		// RFC 9309 §2.2.2: rules match the path and the query.
		if !rules.allowed(req.URL.RequestURI()) {
			return nil, fmt.Errorf("sources: %s%s: %w", host, req.URL.Path, ErrRobots)
		}
	}
	if err := c.pace(req.Context(), host); err != nil {
		return nil, err
	}
	resp, err := c.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		c.block(host, retryAfter(resp.Header.Get("Retry-After"), c.now()))
	}
	return resp, nil
}

// edgarHost reports whether host is one of EDGAR's, the only hosts the contact goes to.
func edgarHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return h == HostSEC || h == HostSECData
}

// userAgent is the User-Agent for a request to host: with the contact for EDGAR only, the
// bare "cactusTrade/<version>" everywhere else (the Fed, BLS, IR feeds and their robots.txt).
func (c *Client) userAgent(host, contact string) string {
	if !edgarHost(host) {
		contact = ""
	}
	return domain.SourcesUserAgent(c.version, contact)
}

// pace waits for the host's next slot (HostInterval apart) and takes it; a host blocked by
// Retry-After is refused at once, without a request.
func (c *Client) pace(ctx context.Context, host string) error {
	c.mu.Lock()
	st := c.state(host)
	now := c.now()
	if now.Before(st.blockedUntil) {
		until := st.blockedUntil
		c.mu.Unlock()
		return fmt.Errorf("sources: %s until %s: %w", host, until.UTC().Format(time.RFC3339), ErrRetryLater)
	}
	at := now
	if st.next.After(at) {
		at = st.next
	}
	st.next = at.Add(hostInterval(host))
	c.mu.Unlock()
	if wait := at.Sub(now); wait > 0 {
		return c.sleep(ctx, wait)
	}
	return nil
}

// hostInterval is the least time between two requests to host.
func hostInterval(host string) time.Duration {
	if host == HostFinnhub {
		return FinnhubInterval
	}
	return HostInterval
}

// state returns host's state (c.mu held).
func (c *Client) state(host string) *hostState {
	st, ok := c.hosts[host]
	if !ok {
		st = &hostState{}
		c.hosts[host] = st
	}
	return st
}

// block keeps requests away from host for d.
func (c *Client) block(host string, d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state(host)
	if until := c.now().Add(d); until.After(st.blockedUntil) {
		st.blockedUntil = until
	}
}

// retryAfter reads a Retry-After header (seconds or an HTTP date) as a wait from now,
// between one second and maxRetryAfter; none or unreadable = defaultRetryAfter.
func retryAfter(v string, now time.Time) time.Duration {
	d := defaultRetryAfter
	if s, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
		d = time.Duration(min(max(s, 0), int64(maxRetryAfter/time.Second))) * time.Second
	} else if t, err := http.ParseTime(v); err == nil {
		d = t.Sub(now)
	}
	return min(max(d, time.Second), maxRetryAfter)
}

// dialContext connects only to public addresses: the name is checked (ForbiddenHost), then
// every address it resolves to (domain.PublicAddr), and the connection goes to a checked
// address, so a name cannot resolve to one thing for the check and another for the dial.
func (c *Client) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("sources: dial %q: %w", addr, err)
	}
	if domain.ForbiddenHost(host) {
		return nil, fmt.Errorf("sources: dial %s: %w", host, ErrForbiddenAddress)
	}
	var ips []netip.Addr
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		ips = []netip.Addr{a}
	} else if ips, err = c.lookup(ctx, host); err != nil {
		return nil, fmt.Errorf("sources: resolve %s: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("sources: %s has no address", host)
	}
	for _, ip := range ips {
		if !c.addrOK(ip) {
			return nil, fmt.Errorf("sources: %s resolves to %s: %w", host, ip, ErrForbiddenAddress)
		}
	}
	var last error
	for _, ip := range ips {
		conn, err := c.dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, fmt.Errorf("sources: dial %s: %w", host, last)
}

// addrOK reports whether a may be dialled.
func (c *Client) addrOK(a netip.Addr) bool {
	if c.allowLoopback && a.Unmap().IsLoopback() {
		return true
	}
	return domain.PublicAddr(a)
}

// get fetches rawURL under p with the User-Agent for its host (the contact only for EDGAR,
// userAgent) and returns the body (at most
// MaxBody) and its media type. Anything but 200 is an error (429 and 503 wrap ErrRetryLater).
func (c *Client) get(ctx context.Context, rawURL, contact string, p policy, accept string) ([]byte, string, error) {
	return c.getKey(ctx, rawURL, contact, p, accept, "")
}

// getKey is get with the owner's Finnhub key in its header (only under the Finnhub policy;
// RoundTrip refuses it anywhere else). A 401 or 403 from Finnhub is ErrFinnhubKey.
func (c *Client) getKey(ctx context.Context, rawURL, contact string, p policy, accept, finnhubKey string) ([]byte, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || !p.allows(u) {
		return nil, "", fmt.Errorf("sources: %w", ErrNotAllowed)
	}
	req, err := http.NewRequestWithContext(withPolicy(ctx, p), http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("sources: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent(u.Hostname(), contact))
	req.Header.Set("Accept", accept)
	if finnhubKey != "" {
		if !p.finnhub {
			return nil, "", fmt.Errorf("sources: a key outside the Finnhub policy: %w", ErrNotAllowed)
		}
		req.Header.Set(finnhubHeader, finnhubKey)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("sources: GET %s%s: %w", u.Host, u.Path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		err := fmt.Errorf("sources: GET %s%s: HTTP %d", u.Host, u.Path, resp.StatusCode)
		switch {
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
			err = fmt.Errorf("%w: %w", err, ErrRetryLater)
		case p.finnhub && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden):
			err = fmt.Errorf("%w: %w", err, ErrFinnhubKey)
		}
		return nil, "", err
	}
	if resp.ContentLength > MaxBody {
		return nil, "", fmt.Errorf("sources: GET %s%s: %w", u.Host, u.Path, ErrTooLarge)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil {
		return nil, "", fmt.Errorf("sources: GET %s%s: %w", u.Host, u.Path, err)
	}
	if len(body) > MaxBody {
		return nil, "", fmt.Errorf("sources: GET %s%s: %w", u.Host, u.Path, ErrTooLarge)
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return body, mt, nil
}

// robotsFor returns u's host's robots rules for userAgent, reading its robots.txt when it
// has not been read in the last RobotsMaxAge (RFC 9309): 200 = its rules; 4xx = no rules
// (everything allowed); 5xx or no answer = an error now (nothing fetched; read again next
// time).
func (c *Client) robotsFor(ctx context.Context, u *url.URL, userAgent string) (robotsRules, error) {
	host := strings.ToLower(u.Host)
	c.mu.Lock()
	st := c.state(host)
	if !st.robotsAt.IsZero() && c.now().Sub(st.robotsAt) < RobotsMaxAge {
		r := st.robots
		c.mu.Unlock()
		return r, nil
	}
	c.mu.Unlock()
	c.robotsMu.Lock()
	defer c.robotsMu.Unlock()
	c.mu.Lock()
	if st := c.state(host); !st.robotsAt.IsZero() && c.now().Sub(st.robotsAt) < RobotsMaxAge {
		r := st.robots
		c.mu.Unlock()
		return r, nil
	}
	c.mu.Unlock()
	ru := url.URL{Scheme: "https", Host: u.Host, Path: RobotsPath}
	// Marked: the robots.txt request and its redirects are not checked against robots.txt.
	req, err := http.NewRequestWithContext(context.WithValue(ctx, robotsKey{}, true), http.MethodGet, ru.String(), nil)
	if err != nil {
		return robotsRules{}, fmt.Errorf("sources: robots.txt: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/plain")
	resp, err := c.hc.Do(req)
	if err != nil {
		return robotsRules{}, fmt.Errorf("sources: robots.txt of %s: %w", host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var rules robotsRules
	switch {
	case resp.StatusCode == http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxRobots))
		if err != nil {
			return robotsRules{}, fmt.Errorf("sources: robots.txt of %s: %w", host, err)
		}
		rules = parseRobots(string(body), productToken)
	case resp.StatusCode == http.StatusTooManyRequests:
		return robotsRules{}, fmt.Errorf("sources: robots.txt of %s: HTTP 429: %w", host, ErrRetryLater)
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		// "Unavailable": no rules (RFC 9309 §2.3.1.3).
	default:
		return robotsRules{}, fmt.Errorf("sources: robots.txt of %s: HTTP %d: nothing fetched", host, resp.StatusCode)
	}
	c.mu.Lock()
	st = c.state(host)
	st.robots, st.robotsAt = rules, c.now()
	c.mu.Unlock()
	return rules, nil
}
