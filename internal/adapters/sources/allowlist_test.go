package sources

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// allowedHosts are the fixed hosts (D80). Adding one needs the owner's decision and a live
// verification recorded in docs/sources.md.
// finnhub.io: the owner's decision R119 (2026-12-21), verified live (docs/sources.md).
var allowedHosts = []string{HostSEC, HostSECData, HostFed, HostBLS, HostFinnhub}

// xmlNamespaces are URL literals that only name an XML namespace; nothing is fetched there.
var xmlNamespaces = []string{"http://purl.org/dc/elements/1.1/ date"}

// hostLike finds a host name in a literal (a dotted name ending in a common top-level
// domain).
var hostLike = regexp.MustCompile(`(?i)\b[a-z0-9-]+(\.[a-z0-9-]+)*\.(gov|com|org|net|io|edu|us|uk|co|info|biz|app|dev|xyz|me)\b`)

// TestAllowlistHosts pins the list: only the D80 hosts, https URLs, GET paths, and
// home.treasury.gov absent (no machine-readable calendar, 2026-12-03).
func TestAllowlistHosts(t *testing.T) {
	for _, e := range Allowlist {
		if !slices.Contains(allowedHosts, e.Host) || !e.Source.Valid() || e.Source == domain.SourceFeeds {
			t.Errorf("endpoint %+v", e)
		}
		u, err := url.Parse(e.URL())
		if err != nil || u.Scheme != "https" || u.Host != e.Host || !strings.HasPrefix(e.Path, "/") {
			t.Errorf("endpoint URL %q", e.URL())
		}
		switch {
		case e.Source == domain.SourceFinnhub && allowedFixed(u):
			t.Errorf("%s: Finnhub is reached only under its own policy", e.URL())
		case e.Source != domain.SourceFinnhub && !e.Prefix && !allowedFixed(u):
			t.Errorf("%s is not allowed by allowedFixed", e.URL())
		}
	}
	for _, h := range allowedHosts {
		if strings.Contains(h, "treasury") {
			t.Fatal("home.treasury.gov is not verified")
		}
	}
	for _, s := range []string{
		"https://www.sec.gov/files/company_tickers.json",
		"https://data.sec.gov/submissions/CIK0000320193.json",
		"https://www.federalreserve.gov/feeds/press_monetary.xml",
		"https://www.bls.gov/schedule/news_release/bls.ics",
		"https://www.sec.gov/robots.txt",
	} {
		u, _ := url.Parse(s)
		if !allowedFixed(u) {
			t.Errorf("%s refused", s)
		}
	}
	for _, s := range []string{
		"http://www.sec.gov/files/company_tickers.json",
		"https://www.sec.gov/cgi-bin/browse-edgar",
		"https://data.sec.gov/submissions/CIK1.json",
		"https://data.sec.gov/submissions/CIK000032019x.json",
		"https://data.sec.gov/api/xbrl/companyfacts/CIK0000320193.json",
		"https://www.sec.gov:8443/files/company_tickers.json",
		"https://user@www.sec.gov/files/company_tickers.json",
		"https://www.sec.gov/files/company_tickers.json?x=1",
		"https://home.treasury.gov/robots.txt",
		"https://www.federalreserve.gov/feeds/press_all.xml",
		"https://evil.example.com/robots.txt",
		"https://www.sec.gov.evil.example.com/files/company_tickers.json",
	} {
		u, _ := url.Parse(s)
		if allowedFixed(u) {
			t.Errorf("%s allowed", s)
		}
	}
	// Every fixed source but the feeds has endpoints, and only verified sources may be on.
	for _, src := range domain.NoteSources {
		has := slices.ContainsFunc(Allowlist, func(e Endpoint) bool { return e.Source == src })
		if has == (src == domain.SourceFeeds) {
			t.Errorf("source %s: endpoints %v", src, has)
		}
	}
}

// packageLiterals returns every string literal of the package's non-test files (imports
// left out), with its position.
func packageLiterals(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		af, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		imports, tags := map[*ast.BasicLit]bool{}, map[*ast.BasicLit]bool{}
		for _, im := range af.Imports {
			imports[im.Path] = true
		}
		ast.Inspect(af, func(n ast.Node) bool {
			if f, ok := n.(*ast.Field); ok && f.Tag != nil {
				tags[f.Tag] = true
			}
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING || imports[lit] {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if tags[lit] { // a struct tag: its xml and json names are checked
				for _, k := range []string{"xml", "json"} {
					if v := reflect.StructTag(s).Get(k); v != "" {
						out[v] = fset.Position(lit.Pos()).String()
					}
				}
				return true
			}
			out[s] = fset.Position(lit.Pos()).String()
			return true
		})
	}
	return out
}

// TestNoURLOutsideAllowlist parses every non-test Go file of this package and fails on any
// URL literal other than "https://", the EDGAR archive link prefix and the XML namespaces,
// and on any host name other than the allowlisted ones. A client that builds an address any
// other way cannot hide a new host from this test.
func TestNoURLOutsideAllowlist(t *testing.T) {
	lits := packageLiterals(t)
	hosts := 0
	for s, pos := range lits {
		if strings.Contains(s, "://") && s != "https://" && s != LinkSECArchives && !slices.Contains(xmlNamespaces, s) {
			t.Errorf("%s: URL literal %q is not on the allowlist (D80)", pos, s)
		}
		if strings.HasPrefix(s, "http://") && !slices.Contains(xmlNamespaces, s) {
			t.Errorf("%s: plain-http literal %q", pos, s)
		}
		for _, h := range hostLike.FindAllString(s, -1) {
			if slices.Contains(xmlNamespaces, s) && h == "purl.org" {
				continue
			}
			hosts++
			if !slices.Contains(allowedHosts, strings.ToLower(h)) {
				t.Errorf("%s: host %q in %q is not on the allowlist (D80)", pos, h, s)
			}
		}
	}
	if hosts < len(allowedHosts) {
		t.Fatalf("scanned %d host literals; the allowlist has %d", hosts, len(allowedHosts))
	}
}

// TestGETOnly: the package names no method but GET (no http.MethodPost and the like, no
// "POST" literal, no http.Post/PostForm/Head helper), and every request it builds is a GET.
func TestGETOnly(t *testing.T) {
	for s, pos := range packageLiterals(t) {
		switch strings.ToUpper(s) {
		case "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "CONNECT", "TRACE":
			t.Errorf("%s: method literal %q", pos, s)
		}
	}
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	built := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				switch x.Sel.Name {
				case "MethodPost", "MethodPut", "MethodPatch", "MethodDelete", "MethodHead", "MethodOptions", "MethodConnect", "MethodTrace",
					"Post", "PostForm", "Head":
					t.Errorf("%s: %s", fset.Position(x.Pos()), x.Sel.Name)
				}
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok || (sel.Sel.Name != "NewRequestWithContext" && sel.Sel.Name != "NewRequest") {
					return true
				}
				built++
				m, ok := x.Args[1].(*ast.SelectorExpr)
				if !ok || m.Sel.Name != "MethodGet" {
					t.Errorf("%s: a request that is not a GET", fset.Position(x.Pos()))
				}
			}
			return true
		})
	}
	if built == 0 {
		t.Fatal("no request found to check")
	}
}

// TestDomainHostsMatch: the hosts the app shows (domain.SourceHosts) are the allowlist's.
func TestDomainHostsMatch(t *testing.T) {
	for _, src := range domain.NoteSources {
		var hosts []string
		for _, e := range Allowlist {
			if e.Source == src && !slices.Contains(hosts, e.Host) {
				hosts = append(hosts, e.Host)
			}
		}
		if !slices.Equal(hosts, domain.SourceHosts(src)) {
			t.Errorf("%s: allowlist %v, domain %v", src, hosts, domain.SourceHosts(src))
		}
	}
}
