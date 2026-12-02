package domain

import (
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
