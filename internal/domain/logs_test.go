package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidateLogFilter(t *testing.T) {
	ok := []struct {
		in   LogFilter
		want LogFilter
	}{
		{LogFilter{}, LogFilter{MinLevel: LogDebug, Limit: DefaultLogPage}},
		{LogFilter{MinLevel: "warn", Query: "  abc  ", Limit: 500}, LogFilter{MinLevel: LogWarn, Query: "abc", Limit: 500}},
		{LogFilter{MinLevel: "ERROR", Limit: 1, Before: 7}, LogFilter{MinLevel: LogError, Limit: 1, Before: 7}},
	}
	for _, tc := range ok {
		got, err := ValidateLogFilter(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("%+v → %+v %v, want %+v", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []LogFilter{
		{MinLevel: "TRACE"}, {Limit: -1}, {Limit: 501}, {Query: strings.Repeat("x", 201)},
	} {
		if _, err := ValidateLogFilter(bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestLogFilterMatch(t *testing.T) {
	e := LogEntry{At: time.Unix(0, 0), Level: LogWarn, Msg: "request failed", Attrs: []LogAttr{{"path", "/api/v1/llm/profiles"}, {"error_id", "a1b2c3"}}}
	tests := []struct {
		f    LogFilter
		want bool
	}{
		{LogFilter{MinLevel: LogDebug}, true},
		{LogFilter{MinLevel: LogInfo}, true},
		{LogFilter{MinLevel: LogWarn}, true},
		{LogFilter{MinLevel: LogError}, false},
		{LogFilter{Query: "REQUEST"}, true},
		{LogFilter{Query: "A1B2"}, true},
		{LogFilter{Query: "llm/profiles"}, true},
		{LogFilter{Query: "error_id"}, true},
		{LogFilter{Query: "warn"}, true},
		{LogFilter{Query: "nothing like it"}, false},
		{LogFilter{MinLevel: LogError, Query: "a1b2"}, false},
	}
	for _, tc := range tests {
		if got := tc.f.Match(e); got != tc.want {
			t.Errorf("%+v: %v, want %v", tc.f, got, tc.want)
		}
	}
	if !(LogFilter{MinLevel: LogInfo}).Match(LogEntry{Level: "INFO+2"}) {
		t.Error("an unknown level ranks as INFO")
	}
	if (LogFilter{MinLevel: LogInfo}).Match(LogEntry{Level: "DEBUG"}) {
		t.Error("debug shown at info")
	}
}

func TestRedactLogAttr(t *testing.T) {
	tests := []struct {
		in, want LogAttr
	}{
		{LogAttr{"password", "hunter2"}, LogAttr{"password", Redacted}},
		{LogAttr{"apiKey", "abc"}, LogAttr{"apiKey", Redacted}},
		{LogAttr{"Authorization", "Bearer x"}, LogAttr{"Authorization", Redacted}},
		{LogAttr{"llm.secret", "s"}, LogAttr{"llm.secret", Redacted}},
		{LogAttr{"session_id", "s-1"}, LogAttr{"session_id", "s-1"}}, // an id, not the secret
		{LogAttr{"api_key_id", "k-1"}, LogAttr{"api_key_id", "k-1"}},
		{LogAttr{"token", ""}, LogAttr{"token", ""}},
		{LogAttr{"path", "/api/v1/llm"}, LogAttr{"path", "/api/v1/llm"}},
		{LogAttr{"err", `401: {"error":"bad key sk-ant-api03-abcdefghij"}`}, LogAttr{"err", `401: {"error":"bad key [redacted]"}`}},
		{LogAttr{"err", "Authorization: Bearer abcdefgh12345"}, LogAttr{"err", "Authorization: Bearer [redacted]"}},
		{LogAttr{"err", "url ?api_key=abcdef123&x=1"}, LogAttr{"err", "url ?api_key=[redacted]&x=1"}},
		{LogAttr{"err", `{"password": "longpass1"}`}, LogAttr{"err", `{"password": "[redacted]"}`}},
		{LogAttr{"err", "missing key: foo"}, LogAttr{"err", "missing key: foo"}},
	}
	for _, tc := range tests {
		if got := RedactLogAttr(tc.in); got != tc.want {
			t.Errorf("%+v → %+v, want %+v", tc.in, got, tc.want)
		}
	}
	long := RedactLogText(strings.Repeat("y", MaxLogValueBytes+100))
	if len(long) > MaxLogValueBytes || !strings.HasSuffix(long, "…") {
		t.Errorf("long value: %d bytes", len(long))
	}
}

func TestLogFilterRegexAndFilters(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	req := LogEntry{At: at, Level: LogInfo, Msg: RequestLogMsg, Attrs: []LogAttr{{"path", "/api/v1/llm/profiles"}, {"status", "500"}, {"account_id", "acc-1"}}}
	t212 := LogEntry{At: at.Add(time.Hour), Level: LogWarn, Msg: "Trading 212 rate limit hit", Attrs: []LogAttr{{"op", "account_summary"}, {"req.account_id", "acc-2"}}}
	tls := LogEntry{At: at.Add(2 * time.Hour), Level: LogWarn, Msg: "http: TLS handshake error from 192.168.65.1:41753"}
	tests := []struct {
		name string
		f    LogFilter
		want [3]bool // req, t212, tls
	}{
		{"everything", LogFilter{}, [3]bool{true, true, true}},
		{"regex on key=value", LogFilter{Query: `rx:^status=5\d\d$`}, [3]bool{true, false, false}},
		{"regex is case-insensitive", LogFilter{Query: `rx:trading\s+212`}, [3]bool{false, true, false}},
		{"regex can be case-sensitive", LogFilter{Query: `rx:(?-i)trading`}, [3]bool{false, false, false}},
		{"regex alternation", LogFilter{Query: `rx:rate limit|handshake`}, [3]bool{false, true, true}},
		{"regex on an ip", LogFilter{Query: `rx:\b192\.168\.\d+\.\d+`}, [3]bool{false, false, true}},
		{"plain key=value", LogFilter{Query: "op=account_summary"}, [3]bool{false, true, false}},
		{"plain text with rx inside is plain", LogFilter{Query: "x rx:"}, [3]bool{false, false, false}},
		{"exclude plain", LogFilter{Exclude: "tls handshake"}, [3]bool{true, true, false}},
		{"exclude regex", LogFilter{Exclude: `rx:^http`}, [3]bool{false, true, false}},
		{"include and exclude", LogFilter{Query: "rx:.", Exclude: "rate limit"}, [3]bool{true, false, true}},
		{"since", LogFilter{Since: at.Add(time.Hour)}, [3]bool{false, true, true}},
		{"until (exclusive)", LogFilter{Until: at.Add(time.Hour)}, [3]bool{true, false, false}},
		{"account, also inside a group", LogFilter{Account: "acc-2"}, [3]bool{false, true, false}},
		{"hide request lines", LogFilter{HideRequests: true}, [3]bool{false, true, true}},
		{"level with regex", LogFilter{MinLevel: LogWarn, Query: "rx:account"}, [3]bool{false, true, false}},
		{"an invalid regex matches nothing", LogFilter{Query: "rx:(unclosed"}, [3]bool{false, false, false}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for i, e := range []LogEntry{req, t212, tls} {
				if got := tc.f.Match(e); got != tc.want[i] {
					t.Errorf("line %d (%s): %v, want %v", i, e.Msg, got, tc.want[i])
				}
			}
		})
	}
}

func TestValidateLogFilterRegex(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	for _, ok := range []LogFilter{
		{Query: `rx:status=5\d\d`},
		{Exclude: "rx:^http$"},
		{Query: "rx:(?-i)ERROR"},
		{Since: at, Until: at.Add(time.Minute)},
		{Since: at},
		{Until: at},
		{Account: " acc-1 ", HideRequests: true},
	} {
		if _, err := ValidateLogFilter(ok); err != nil {
			t.Errorf("%+v refused: %v", ok, err)
		}
	}
	for _, bad := range []struct {
		f     LogFilter
		field string
		text  string
	}{
		{LogFilter{Query: "rx:(unclosed"}, "q", "missing closing )"},
		{LogFilter{Query: "rx:a(?=b)"}, "q", "not a valid regular expression"}, // RE2 has no look-ahead
		{LogFilter{Exclude: "rx:[z-a]"}, "exclude", "invalid character class range"},
		{LogFilter{Query: "rx:  "}, "q", "needs a regular expression after it"},
		{LogFilter{Exclude: strings.Repeat("x", 201)}, "exclude", "200"},
		{LogFilter{Account: strings.Repeat("x", 65)}, "account", "64"},
		{LogFilter{Since: at, Until: at}, "until", "after since"},
	} {
		_, err := ValidateLogFilter(bad.f)
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Field != bad.field || !strings.Contains(ve.Error(), bad.text) {
			t.Errorf("%+v: %v, want %s: …%s…", bad.f, err, bad.field, bad.text)
		}
	}
	if _, err := (LogFilter{Exclude: "rx:("}).Matcher(); err == nil {
		t.Error("Matcher accepted a bad exclude")
	}
}
