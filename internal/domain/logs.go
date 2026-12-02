package domain

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
	"time"
)

// App logs in the web app (R82, owner 2026-12-02: "Add functionality to view the app logs, this
// will give the user a way to see why things failed in the app"). The server keeps its newest
// log lines in memory; an admin reads them on the Logs page. A failed request answers with an
// error reference that its log lines carry, so the full error is one search away.

// Log levels as the page filters them.
const (
	LogDebug = "DEBUG"
	LogInfo  = "INFO"
	LogWarn  = "WARN"
	LogError = "ERROR"
)

// Bounds of the in-memory log and of one answer.
const (
	LogCapacity      = 5000 // lines kept (the oldest are dropped)
	MaxLogPage       = 500
	DefaultLogPage   = 200
	MaxLogValueBytes = 4096 // a longer attribute value is cut
	MaxLogQuery      = 200
)

// LogAttr is one attribute of a log line, as text. Groups are flattened with dots ("err.op").
type LogAttr struct {
	Key, Value string
}

// LogEntry is one log line. Seq increases by one per line kept since the process started.
type LogEntry struct {
	Seq   int64
	At    time.Time
	Level string
	Msg   string
	Attrs []LogAttr
}

// LogFilter selects log lines, newest first, at most Limit, older than Before (0 = newest):
//   - MinLevel: at least this level;
//   - Query: lines containing it (case-insensitive) in the message, the level or any attribute
//     ("key=value" too, so "status=500" works); "rx:" before it makes it a regular expression
//     (RE2: no look-around or back-references, never slow), case-insensitive unless it
//     starts with (?-i);
//   - Exclude: lines matching it (same rules) are left out;
//   - Since / Until: at or after / before these times (zero = no bound);
//   - Account: lines naming this account (account_id);
//   - HideRequests: leave out the one line per HTTP request ("http").
type LogFilter struct {
	MinLevel     string
	Query        string
	Exclude      string
	Since, Until time.Time
	Account      string
	HideRequests bool
	Before       int64
	Limit        int
}

// LogRegexPrefix marks a search as a regular expression (owner, 2026-12-02).
const LogRegexPrefix = "rx:"

// RequestLogMsg is the message of the per-request log line (internal/adapters/http).
const RequestLogMsg = "http"

// logRank orders the levels; unknown levels rank as INFO.
func logRank(level string) int {
	switch strings.ToUpper(level) {
	case LogDebug:
		return 0
	case LogWarn:
		return 2
	case LogError:
		return 3
	}
	return 1
}

// ValidateLogFilter checks a filter from a request and fills the defaults.
func ValidateLogFilter(f LogFilter) (LogFilter, error) {
	switch strings.ToUpper(f.MinLevel) {
	case "":
		f.MinLevel = LogDebug
	case LogDebug, LogInfo, LogWarn, LogError:
		f.MinLevel = strings.ToUpper(f.MinLevel)
	default:
		return LogFilter{}, Invalid("level", "DEBUG, INFO, WARN or ERROR")
	}
	f.Query, f.Exclude, f.Account = strings.TrimSpace(f.Query), strings.TrimSpace(f.Exclude), strings.TrimSpace(f.Account)
	for _, c := range []struct{ field, v string }{{"q", f.Query}, {"exclude", f.Exclude}} {
		if len(c.v) > MaxLogQuery {
			return LogFilter{}, Invalid(c.field, "at most 200 characters")
		}
		if _, err := newLogMatcher(c.v); err != nil {
			return LogFilter{}, Invalid(c.field, err.Error())
		}
	}
	if len(f.Account) > 64 {
		return LogFilter{}, Invalid("account", "at most 64 characters")
	}
	if !f.Since.IsZero() && !f.Until.IsZero() && !f.Until.After(f.Since) {
		return LogFilter{}, Invalid("until", "must be after since")
	}
	switch {
	case f.Limit == 0:
		f.Limit = DefaultLogPage
	case f.Limit < 1 || f.Limit > MaxLogPage:
		return LogFilter{}, Invalid("limit", "1 to 500")
	}
	return f, nil
}

// logMatcher is a compiled search: plain text (lower case) or a regular expression.
type logMatcher struct {
	plain string
	re    *regexp.Regexp
}

// newLogMatcher compiles q; an empty search matches every line.
func newLogMatcher(q string) (logMatcher, error) {
	if expr, ok := strings.CutPrefix(q, LogRegexPrefix); ok {
		if strings.TrimSpace(expr) == "" {
			return logMatcher{}, errors.New("rx: needs a regular expression after it")
		}
		re, err := regexp.Compile("(?i)" + expr)
		if err != nil {
			var se *syntax.Error
			if errors.As(err, &se) {
				return logMatcher{}, fmt.Errorf("not a valid regular expression: %s in %q", se.Code, se.Expr)
			}
			return logMatcher{}, fmt.Errorf("not a valid regular expression: %w", err)
		}
		return logMatcher{re: re}, nil
	}
	return logMatcher{plain: strings.ToLower(q)}, nil
}

func (m logMatcher) text(s string) bool {
	if m.re != nil {
		return m.re.MatchString(s)
	}
	return strings.Contains(strings.ToLower(s), m.plain)
}

// line reports whether the message, the level or an attribute ("key", "value" or
// "key=value") matches.
func (m logMatcher) line(e LogEntry) bool {
	if m.text(e.Msg) || m.text(e.Level) {
		return true
	}
	for _, a := range e.Attrs {
		if m.text(a.Key+"="+a.Value) || m.text(a.Value) {
			return true
		}
	}
	return false
}

// Matcher compiles f once for many lines (Before and Limit are applied by the reader).
func (f LogFilter) Matcher() (func(LogEntry) bool, error) {
	inc, err := newLogMatcher(f.Query)
	if err != nil {
		return nil, Invalid("q", err.Error())
	}
	exc, err := newLogMatcher(f.Exclude)
	if err != nil {
		return nil, Invalid("exclude", err.Error())
	}
	min := logRank(f.MinLevel)
	return func(e LogEntry) bool {
		switch {
		case logRank(e.Level) < min,
			!f.Since.IsZero() && e.At.Before(f.Since),
			!f.Until.IsZero() && !e.At.Before(f.Until),
			f.HideRequests && e.Msg == RequestLogMsg,
			f.Account != "" && !hasAttr(e, "account_id", f.Account),
			f.Query != "" && !inc.line(e),
			f.Exclude != "" && exc.line(e):
			return false
		}
		return true
	}, nil
}

// Match reports whether e passes f; an invalid search matches nothing.
func (f LogFilter) Match(e LogEntry) bool {
	m, err := f.Matcher()
	return err == nil && m(e)
}

// hasAttr reports whether e has key (at any group depth: "x.account_id") equal to value.
func hasAttr(e LogEntry, key, value string) bool {
	for _, a := range e.Attrs {
		if (a.Key == key || strings.HasSuffix(a.Key, "."+key)) && a.Value == value {
			return true
		}
	}
	return false
}

// secretKey matches attribute names whose values must never be shown: nothing logs a secret
// (CLAUDE.md §7), and this keeps it so on the page if a line ever did.
var secretKey = regexp.MustCompile(`(?i)(pass(word|phrase)?|secret|token|api[_-]?key|private[_-]?key|authorization|cookie|session|credential|master[_-]?key)`)

// secretValue matches secret-looking text inside a value: a bearer token, a key=value pair
// with a secret name, or an "sk-…" style API key.
var secretValue = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}|((?:pass(?:word)?|secret|token|api[_-]?key|access[_-]?key|private[_-]?key)["']?\s*[:=]\s*["']?)[^\s"'&,;]{4,}|\b(sk-[A-Za-z0-9_-]{8,})`)

// Redacted replaces a hidden value.
const Redacted = "[redacted]"

// RedactLogAttr hides a value under a secret-looking key and secret-looking text in any
// value, and cuts a value to MaxLogValueBytes.
func RedactLogAttr(a LogAttr) LogAttr {
	if secretKey.MatchString(a.Key) && a.Value != "" && !isLogID(a.Key) {
		return LogAttr{Key: a.Key, Value: Redacted}
	}
	a.Value = RedactLogText(a.Value)
	return a
}

// isLogID: a key naming an id of something secret ("session_id", "api_key_id") is an id, not
// the secret (CLAUDE.md §7: log IDs).
func isLogID(key string) bool {
	return strings.HasSuffix(strings.ToLower(key), "id")
}

// RedactLogText hides secret-looking text in s and cuts it to MaxLogValueBytes.
func RedactLogText(s string) string {
	s = secretValue.ReplaceAllStringFunc(s, func(m string) string {
		sub := secretValue.FindStringSubmatch(m)
		switch {
		case sub[1] != "":
			return sub[1] + Redacted
		case sub[2] != "":
			return sub[2] + Redacted
		}
		return Redacted
	})
	return Truncate(s, MaxLogValueBytes)
}
