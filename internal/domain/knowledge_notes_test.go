package domain

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestCleanNoteText(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"  Plain   title \n", "Plain title"},
		{"a\x00b\x1bc\u0085d", "abc d"},
		{"evil\u202Egnp.exe", "evilgnp.exe"},
		{"zero\u200Bwidth\uFEFF", "zerowidth"},
		{"<script>alert(1)</script>", "<script>alert(1)</script>"}, // stays text
		{"line\u2028sep", "line sep"},
		{"bad\xffutf8", "bad\uFFFDutf8"},
		{"\t\n", ""},
	} {
		if got := CleanNoteText(c.in, MaxNoteTitle); got != c.want {
			t.Errorf("CleanNoteText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	long := strings.Repeat("é", 400)
	if got := CleanNoteText(long, MaxNoteTitle); len(got) > MaxNoteTitle || !strings.HasSuffix(got, "…") {
		t.Fatalf("long text = %d bytes", len(got))
	}
}

func TestCleanCode(t *testing.T) {
	for in, want := range map[string]string{"8-K": "8-K", "2.02\t": "2.02", "<b>x</b>": "bx/b", "10-K/A": "10-K/A", "ä1": "1", strings.Repeat("a", 40): strings.Repeat("a", 16)} {
		if got := CleanCode(in); got != want {
			t.Errorf("CleanCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNoteLinkOK(t *testing.T) {
	for link, ok := range map[string]bool{
		"https://www.sec.gov/Archives/edgar/data/1/2/x.htm": true, "http://ir.example.com/a": true,
		"javascript:alert(1)": false, "https://user:pw@example.com/": false, "ftp://example.com/": false,
		"https://exa mple.com/": false, "": false, "/relative": false, "https://" + strings.Repeat("a", MaxNoteURL): false,
		"https://example.com/\x00": false,
	} {
		if NoteLinkOK(link) != ok {
			t.Errorf("NoteLinkOK(%q) = %v", link, !ok)
		}
	}
}

func TestNewNote(t *testing.T) {
	at := time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC)
	it := SourceItem{Kind: NoteFiling, Title: " 8-K:  items\n2.02 ", URL: "https://www.sec.gov/x", Codes: []string{"8-K", "", "2.02", "<9.01>"}}
	n, err := NewNote("n1", SourceEDGAR, 1001, it, at)
	if err != nil {
		t.Fatal(err)
	}
	if n.Title != "8-K: items 2.02" || !n.PublishedAt.Equal(at) || strings.Join(n.Codes, ",") != "8-K,2.02,9.01" {
		t.Fatalf("note = %+v", n)
	}
	if n.ContentHash != NoteHash(SourceEDGAR, NoteFiling, 1001, "https://www.sec.gov/x", "8-K: items 2.02") || len(n.ContentHash) != 64 {
		t.Fatalf("hash %q", n.ContentHash)
	}
	// The same item another day is the same note; another share's is not.
	again, _ := NewNote("n2", SourceEDGAR, 1001, SourceItem{Kind: NoteFiling, Title: "8-K: items 2.02", URL: "https://www.sec.gov/x", PublishedAt: at.Add(time.Hour)}, at.Add(24*time.Hour))
	other, _ := NewNote("n3", SourceEDGAR, 1002, it, at)
	if again.ContentHash != n.ContentHash || other.ContentHash == n.ContentHash {
		t.Fatal("hash identity")
	}
	for name, mod := range map[string]func(*KnowledgeNote){
		"no id":        func(n *KnowledgeNote) { n.ID = "" },
		"long id":      func(n *KnowledgeNote) { n.ID = strings.Repeat("i", 65) },
		"source":       func(n *KnowledgeNote) { n.Source = "web" },
		"kind":         func(n *KnowledgeNote) { n.Kind = "html" },
		"link":         func(n *KnowledgeNote) { n.URL = "javascript:x" },
		"title":        func(n *KnowledgeNote) { n.Title = "" },
		"dirty title":  func(n *KnowledgeNote) { n.Title = "a\x00b" },
		"codes":        func(n *KnowledgeNote) { n.Codes = make([]string, 17) },
		"bad code":     func(n *KnowledgeNote) { n.Codes = []string{"<x>"} },
		"instrument":   func(n *KnowledgeNote) { n.Instrument = -1 },
		"no time":      func(n *KnowledgeNote) { n.PublishedAt = time.Time{} },
		"hash":         func(n *KnowledgeNote) { n.ContentHash = strings.Repeat("0", 64) },
		"summary long": func(n *KnowledgeNote) { n.Summary = strings.Repeat("s", 4001) },
	} {
		bad := n
		bad.Codes = append([]string(nil), n.Codes...)
		mod(&bad)
		if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := NewNote("n4", SourceFed, 0, SourceItem{Kind: NoteRelease, Title: "\u200B", URL: "https://www.federalreserve.gov/x"}, at); err == nil {
		t.Fatal("a note without a title")
	}
}

func TestEventDayFlags(t *testing.T) {
	closeAt := time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC)
	from := closeAt.Add(-24 * time.Hour)
	note := func(src NoteSource, k NoteKind, inst InstrumentID, at time.Time, codes ...string) KnowledgeNote {
		return KnowledgeNote{Source: src, Kind: k, Instrument: inst, PublishedAt: at, Codes: codes}
	}
	for _, c := range []struct {
		name            string
		notes           []KnowledgeNote
		release, filing bool
	}{
		{"none", nil, false, false},
		{"cpi today", []KnowledgeNote{note(SourceBLS, NoteRelease, 0, closeAt.Add(-7*time.Hour), CodeCPI)}, true, false},
		{"jobs at the close", []KnowledgeNote{note(SourceBLS, NoteRelease, 0, closeAt, CodeJobs)}, true, false},
		{"fomc yesterday before the window", []KnowledgeNote{note(SourceFed, NoteRelease, 0, from, CodeFOMC)}, false, false},
		{"cpi tomorrow", []KnowledgeNote{note(SourceBLS, NoteRelease, 0, closeAt.Add(time.Hour), CodeCPI)}, false, false},
		{"other release", []KnowledgeNote{note(SourceFed, NoteRelease, 0, closeAt.Add(-time.Hour), CodeMonetary)}, false, false},
		{"release tied to a share is not market-wide", []KnowledgeNote{note(SourceFed, NoteRelease, 7, closeAt.Add(-time.Hour), CodeFOMC)}, false, false},
		{"8-K of the share", []KnowledgeNote{note(SourceEDGAR, NoteFiling, 7, closeAt.Add(-time.Hour), Form8K, "2.02")}, false, true},
		{"8-K of another share", []KnowledgeNote{note(SourceEDGAR, NoteFiling, 8, closeAt.Add(-time.Hour), Form8K)}, false, false},
		{"10-Q of the share", []KnowledgeNote{note(SourceEDGAR, NoteFiling, 7, closeAt.Add(-time.Hour), "10-Q")}, false, false},
		{"feed item", []KnowledgeNote{note(SourceFeeds, NoteFeedItem, 7, closeAt.Add(-time.Hour), Form8K)}, false, false},
		{"both", []KnowledgeNote{
			note(SourceEDGAR, NoteFiling, 7, closeAt.Add(-time.Hour), Form8K),
			note(SourceFed, NoteRelease, 0, closeAt.Add(-2*time.Hour), CodeFOMC),
		}, true, true},
	} {
		r, f := EventDayFlags(c.notes, 7, from, closeAt)
		if r != c.release || f != c.filing {
			t.Errorf("%s: release %v filing %v", c.name, r, f)
		}
	}
	if (KnowledgeNote{Kind: NoteFiling, Instrument: 0, Codes: []string{Form8K}}).Is8K(0) {
		t.Fatal("an 8-K for instrument 0")
	}
}

func TestFilingTitle(t *testing.T) {
	for _, c := range []struct {
		form  string
		items []string
		want  string
	}{
		{"8-K", []string{"2.02", "9.01"}, "8-K: 2.02 results of operations, 9.01 financial statements and exhibits"},
		{"8-K", []string{"6.03"}, "8-K: 6.03"},
		{"10-Q", nil, "10-Q filed"},
		{"8-K", []string{"", "<>"}, "8-K filed"},
	} {
		if got := FilingTitle(c.form, c.items); got != c.want {
			t.Errorf("FilingTitle(%s, %v) = %q", c.form, c.items, got)
		}
	}
}

func TestValidateFeedURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://IR.Example.com/feed.xml":      "https://ir.example.com/feed.xml",
		"\thttps://ir.example.com:443/rss\n":   "https://ir.example.com/rss",
		"https://ir.example.com./news?f=rss":   "https://ir.example.com/news?f=rss",
		"https://93.184.216.34/feed":           "https://93.184.216.34/feed",
		"http://ir.example.com/feed":           "",
		"https://ir.example.com:8443/feed":     "",
		"https://user@ir.example.com/feed":     "",
		"https://ir.example.com/feed#x":        "",
		"https://localhost/feed":               "",
		"https://127.0.0.1/feed":               "",
		"https://10.0.0.5/feed":                "",
		"https://192.168.1.1/feed":             "",
		"https://169.254.169.254/latest":       "",
		"https://[::1]/feed":                   "",
		"https://[fd00:ec2::254]/":             "",
		"https://100.64.1.1/feed":              "",
		"https://metadata.google.internal/":    "",
		"https://printer.local/feed":           "",
		"https://intranet/feed":                "",
		"https://router.home.arpa/rss":         "",
		"file:///etc/passwd":                   "",
		"https://ir.example.com/" + "\x7f":     "",
		"":                                     "",
		"https://" + strings.Repeat("a", 2100): "",
	} {
		got, err := ValidateFeedURL(raw)
		if (want == "") != (err != nil) || got != want {
			t.Errorf("ValidateFeedURL(%q) = %q %v, want %q", raw, got, err, want)
		}
	}
}

func TestPublicAddr(t *testing.T) {
	for s, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true, "10.1.1.1": false, "172.16.0.1": false, "127.0.0.2": false,
		"169.254.1.1": false, "0.0.0.0": false, "224.0.0.1": false, "::1": false, "fe80::1": false, "fc00::1": false,
		"::ffff:10.0.0.1": false, "100.100.1.1": false, "198.18.0.1": false, "2001:db8::1": false, "255.255.255.255": false,
		// IPv6 ranges that tunnel or are not routed (review of R85).
		"::808:808": false, "::a00:1": false, // IPv4-compatible
		"2002:808:808::1": false, "2002:a00:1::1": false, "2002:a9fe:a9fe::": false, // 6to4 (public, private, metadata inside)
		"64:ff9b::808:808": false, "64:ff9b::a00:1": false, "64:ff9b::a9fe:a9fe": false, // NAT64
		"64:ff9b:1::808:808": false, "2001::1": false, "2001:0:4136:e378::1": false, // local NAT64, Teredo
		"fec0::1": false, "100::1": false, "100::ffff:ffff:ffff:ffff": false,
		"2001:4860:4860::8888": true, "2003::1": true, "101::1": true,
	} {
		if got := PublicAddr(netip.MustParseAddr(s)); got != want {
			t.Errorf("PublicAddr(%s) = %v", s, got)
		}
	}
	if PublicAddr(netip.Addr{}) {
		t.Fatal("the zero address is public")
	}
	// The embedded IPv4 is read from the right bytes.
	for s, want := range map[string]string{"2002:a00:1::1": "10.0.0.1", "64:ff9b::a9fe:a9fe": "169.254.169.254"} {
		if v4, ok := embeddedIPv4(netip.MustParseAddr(s)); !ok || v4.String() != want {
			t.Errorf("embeddedIPv4(%s) = %v %v", s, v4, ok)
		}
	}
	if _, ok := embeddedIPv4(netip.MustParseAddr("8.8.8.8")); ok {
		t.Fatal("an IPv4 address embeds one")
	}
}

func TestKnowledgeFeedValidate(t *testing.T) {
	at := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	ok := KnowledgeFeed{ID: "f1", Instrument: 1001, URL: "https://ir.example.com/rss", AddedBy: "u1", AddedAt: at, Enabled: true}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(*KnowledgeFeed){
		"id":         func(f *KnowledgeFeed) { f.ID = "" },
		"instrument": func(f *KnowledgeFeed) { f.Instrument = -1 }, // 0 = all shares (R117)
		"time":       func(f *KnowledgeFeed) { f.AddedAt = time.Time{} },
		"url":        func(f *KnowledgeFeed) { f.URL = "https://10.0.0.1/rss" },
		"not norm":   func(f *KnowledgeFeed) { f.URL = "https://IR.example.com/rss" },
	} {
		bad := ok
		mod(&bad)
		if err := bad.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestValidateContact(t *testing.T) {
	for c, ok := range map[string]bool{
		"": true, "ops@example.com": true, "https://example.com/contact": true, "Owner ops@example.com": true,
		"no contact": false, " ops@example.com": false, "ops@example.com (x)": false, "a\\b@example.com": false,
		"ops@example.com\r\nX-Evil: 1": false, "ops@exämple.com": false, strings.Repeat("a", 200) + "@x": false,
	} {
		if err := ValidateContact(c); (err == nil) != ok {
			t.Errorf("ValidateContact(%q) = %v", c, err)
		}
	}
}

func TestSourcesUserAgent(t *testing.T) {
	for _, c := range []struct{ version, contact, want string }{
		{"0.8.0", "ops@example.com", "cactusTrade/0.8.0 (ops@example.com)"},
		{"0.8.0", "", "cactusTrade/0.8.0"},
		{"", "ops@example.com", "cactusTrade/dev (ops@example.com)"},
		{"0.8.0 (evil)", "bad\r\ncontact@x", "cactusTrade/0.8.0evil"},
	} {
		if got := SourcesUserAgent(c.version, c.contact); got != c.want {
			t.Errorf("SourcesUserAgent(%q, %q) = %q", c.version, c.contact, got)
		}
	}
	for _, src := range NoteSources {
		if !src.Valid() {
			t.Fatal(src)
		}
	}
	if NoteSource("x").Valid() || NoteKind("x").Valid() {
		t.Fatal("unknown source or kind valid")
	}
	if !(SourceSettings{On: map[NoteSource]bool{SourceFed: true}}).Enabled(SourceFed) {
		t.Fatal("enabled")
	}
}

func TestFixedSourceDomain(t *testing.T) {
	for h, want := range map[string]bool{
		"sec.gov": true, "www.sec.gov": true, "efts.sec.gov": true, "DATA.SEC.GOV.": true, "federalreserve.gov": true,
		"www.federalreserve.gov": true, "bls.gov": true, "data.bls.gov": true, "notsec.gov": false, "sec.gov.example.com": false,
		"ir.example.com": false, "fed.gov": false, "": false,
	} {
		if got := FixedSourceDomain(h); got != want {
			t.Errorf("FixedSourceDomain(%q) = %v", h, got)
		}
	}
	for _, src := range NoteSources {
		for _, h := range SourceHosts(src) {
			if !FixedSourceDomain(h) {
				t.Errorf("%s is not covered", h)
			}
		}
	}
}

func TestDefaultSourceOn(t *testing.T) {
	var unsaved SourceSettings
	for _, src := range NoteSources {
		if got, want := unsaved.Enabled(src), src == SourceFed; got != want || DefaultSourceOn(src) != want {
			t.Fatalf("%s default %v, want %v", src, got, want)
		}
	}
	saved := SourceSettings{On: map[NoteSource]bool{SourceFed: false}}
	if saved.Enabled(SourceFed) {
		t.Fatal("a saved off must stay off")
	}
	if unsaved.Summaries {
		t.Fatal("AI summaries must default off (D81)")
	}
}
