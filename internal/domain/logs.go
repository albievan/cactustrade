package domain

import (
	"regexp"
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

// LogFilter selects log lines: at least MinLevel, containing Query (case-insensitive, in the
// message or any attribute), older than Before (0 = newest), at most Limit, newest first.
type LogFilter struct {
	MinLevel string
	Query    string
	Before   int64
	Limit    int
}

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
	f.Query = strings.TrimSpace(f.Query)
	if len(f.Query) > MaxLogQuery {
		return LogFilter{}, Invalid("q", "at most 200 characters")
	}
	switch {
	case f.Limit == 0:
		f.Limit = DefaultLogPage
	case f.Limit < 1 || f.Limit > MaxLogPage:
		return LogFilter{}, Invalid("limit", "1 to 500")
	}
	return f, nil
}

// Match reports whether e passes f (Before and Limit are applied by the reader).
func (f LogFilter) Match(e LogEntry) bool {
	if logRank(e.Level) < logRank(f.MinLevel) {
		return false
	}
	if f.Query == "" {
		return true
	}
	q := strings.ToLower(f.Query)
	if strings.Contains(strings.ToLower(e.Msg), q) || strings.Contains(strings.ToLower(e.Level), q) {
		return true
	}
	for _, a := range e.Attrs {
		if strings.Contains(strings.ToLower(a.Key), q) || strings.Contains(strings.ToLower(a.Value), q) {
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
