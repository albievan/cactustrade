# Public sources: what was verified (PLAN 85.10, D80)

cactusTrade reads a few public sources after the close (`internal/adapters/sources`), only
with GET, only from the hosts in `allowlist.go`, at most one request per second per host,
honouring `Retry-After` and robots.txt (read once a day per host), 2 MiB and 15 s per request,
every dialled address checked against `domain.ForbiddenHost` and `domain.PublicAddr`, no
proxy. D80: **a source is switched on only after its robots.txt and terms were verified live
and recorded here**; `domain.SourceTermsVerified` holds the result in code, and the admin's
switch refuses a source that is not verified.

The User-Agent is `cactusTrade/<version> (<contact>)`. The contact is a non-secret admin
setting (Knowledge page → Public sources); it is never in code, tests or this file. EDGAR is
not read without it.

## How it was verified

2026-12-03, by the coder, from a development machine, with `curl` and a generic User-Agent
without any contact (`cactusTrade-verify/0.1 (source check)`): each host's `/robots.txt`, its
terms or policy page where it could be read, and one sample of each endpoint where allowed.
No owner e-mail or other personal detail was sent.

## Sources

| Source | Endpoint(s) | Format | robots.txt (2026-12-03) | Terms / rate (2026-12-03) | Status |
|---|---|---|---|---|---|
| Federal Reserve | `https://www.federalreserve.gov/feeds/press_monetary.xml` | RSS 2.0 (UTF-8 with a byte-order mark; `pubDate` RFC 1123 with a one-digit day, e.g. `Tue, 1 Dec 2026 21:00:00 GMT`; FOMC statements titled "Federal Reserve issues FOMC statement") | none (HTTP 404: no restrictions, RFC 9309) | `https://www.federalreserve.gov/disclaimer.htm`: "Unless otherwise indicated, information on Board's website is in the public domain and may be copied and distributed without permission. Please cite to the Board as the source." RSS feeds are offered for subscription (`/feeds/feeds.htm`). No published rate limit; cactusTrade reads the feed at most every 4 hours. | **verified, may be switched on** |
| SEC EDGAR — filings | `https://data.sec.gov/submissions/CIK##########.json` | JSON: `filings.recent` as parallel arrays (`accessionNumber`, `filingDate`, `acceptanceDateTime`, `form`, `items` e.g. `"2.02,9.01"`, `primaryDocument`), newest first | none (HTTP 404, an S3 "NoSuchKey" answer) | The sample (`CIK0000320193.json`, 163 KB) answered 200 with the generic User-Agent; recorded, trimmed, in `testdata/submissions_CIK0000320193.json`. | part of EDGAR below |
| SEC EDGAR — ticker map | `https://www.sec.gov/files/company_tickers.json` | JSON object of `{cik_str, ticker, title}` | **could not be read**: `www.sec.gov` answered HTTP 403 "Automated access to our sites must comply with SEC.gov's Privacy and Security Policy … visit www.sec.gov/developer for … Fair Access guidelines" to the User-Agent without a contact | SEC's fair-access policy (published at `www.sec.gov/os/accessing-edgar-data`, not readable here for the same reason) asks automated clients to declare a User-Agent with a company name and contact e-mail and to stay at or below 10 requests per second. cactusTrade sends the contact and stays at 1 per second per host. The ticker-map format is from SEC's documentation, not a live sample; the test fixture is synthetic. | **not verified: off** |
| BLS — release schedule | `https://www.bls.gov/schedule/news_release/bls.ics` | iCalendar (RFC 5545), parsed as plain text; CPI ("Consumer Price Index …") and the Employment Situation are kept | **could not be read**: `www.bls.gov` answered HTTP 403 "Access Denied … bot activity that doesn't conform to BLS usage policy is prohibited" (an Akamai block) to `/robots.txt`, `/schedule/news_release/bls.ics` and `/feed/bls_latest.rss` | BLS's usage policy could not be read either. The schedule's exact layout (`DTSTART` with or without a `TZID`, the summaries) is unverified; the fixture `testdata/bls.ics` is synthetic and the parser accepts UTC, New York local time and dates. | **not verified: off** |
| U.S. Treasury | — | — | `https://home.treasury.gov/robots.txt`: `User-agent: * / Allow: /` | No machine-readable release calendar or press-release feed was found on `home.treasury.gov` (its sitemap lists a press-release RSS feed in page titles, but `/news/press-releases/feed`, `/rss.xml`, `/news/rss.xml`, `/news/press-releases.rss` and similar answer 404). Treasury is not an FOMC/CPI/jobs source either. | **left out**: not in the allowlist |
| Company IR feeds | the https address an admin adds per share | RSS 2.0, RSS 1.0 or Atom 1.0 (`encoding/xml`, strict; UTF-8 or ISO-8859-1; an HTML answer is refused) | read per feed host before the first read, once a day | Each feed is added by an admin, who answers for it (audited); redirects only on the feed's host. | may be switched on |

## FOMC dates

No machine-readable FOMC calendar was found: `www.federalreserve.gov/monetarypolicy/fomccalendars.htm`
is an HTML page (cactusTrade parses no HTML) and the Fed's feeds list (`/feeds/feeds.htm`)
offers none. The FOMC event day therefore comes only from an FOMC statement in the monetary
feed, which the Fed publishes at 14:00 New York time on the meeting's last day — after the
pre-open read and before the close. On the statement day itself the agent does not yet
know of it, unless a read happened between the statement and the next entry (it does not:
reads run only while no watched market is in session). CPI and the Employment Situation are
scheduled in advance by BLS, once BLS is verified. See the open question in PLAN 85.11.

## To verify EDGAR and BLS

With the owner's contact set (an e-mail address the agencies can reach):

1. `curl -A "cactusTrade/<version> (<contact>)" https://www.sec.gov/robots.txt` and read
   `https://www.sec.gov/os/accessing-edgar-data` (fair access, rate) and
   `https://www.sec.gov/privacy` (automated access); fetch one `company_tickers.json`.
2. The same for `https://www.bls.gov/robots.txt`, BLS's usage policy page and one
   `bls.ics`; check its `DTSTART` and summary layout against `parseICS`.
3. Record the date, the robots rules and the terms here, and set the source's result in
   `domain.SourceTermsVerified` (code review, like any guardrail change).
