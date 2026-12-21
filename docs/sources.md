# Public sources: what was verified (PLAN 85.10, D80)

cactusTrade reads a few public sources after the close (`internal/adapters/sources`), only
with GET, only from the hosts in `allowlist.go`, at most one request per second per host,
honouring `Retry-After` and robots.txt (read once a day per host), 2 MiB and 15 s per request,
every dialled address checked against `domain.ForbiddenHost` and `domain.PublicAddr`, no
proxy. D80: **a source is switched on only after its robots.txt and terms were verified live
and recorded here**; `domain.SourceTermsVerified` holds the result in code, and the admin's
switch refuses a source that is not verified.

The User-Agent is `cactusTrade/<version> (<contact>)` **for EDGAR only** (`www.sec.gov`,
`data.sec.gov`, their robots.txt included: SEC's fair-access policy asks for a contact). Every
other request — the Federal Reserve, BLS, each IR feed and their robots.txt — carries the
bare `cactusTrade/<version>`; the client enforces it for every request and redirect. The
contact is a non-secret admin setting (Knowledge page → Public sources); it is never in code,
tests or this file. EDGAR is not read without it. BLS gets the contact only if its terms, once
verified, require it (then add `www.bls.gov` to `edgarHost`'s rule in `client.go`, under
review).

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
| News and IR feeds | the https address an admin adds per share (≤ 5), or for all shares (≤ 20, market-wide notes; R117) | RSS 2.0, RSS 1.0 or Atom 1.0 (`encoding/xml`, strict; UTF-8 or ISO-8859-1; an HTML answer is refused) | read per feed host before the first read, once a day | Each feed is added by an admin, who answers for it (audited); redirects only on the feed's host. | may be switched on |
| Finnhub (R119) | `https://finnhub.io/api/v1/news?category=general\|forex\|crypto\|merger` (market news: market-wide feed notes) and `https://finnhub.io/api/v1/company-news?symbol=…&from=YYYY-MM-DD&to=YYYY-MM-DD` (the watched NYSE/Nasdaq shares, ≤ 150 a read, from the previous read minus a day, 3 days the first time; that share's notes) — verified 2026-12-21 from `https://finnhub.io/static/swagger.json` | JSON array of `{category, datetime (unix s), headline, id, image, related, source, summary, url}`; only `headline`, `url` (http/https) and `datetime` are kept, ≤ 500 items | `https://finnhub.io/robots.txt` (2026-12-21): `Disallow: /terms-of-service`, `/faq`; `Allow: /` | `https://finnhub.io/terms-of-service` (2026-12-21): data "strictly for personal use"; do not "redistribute or share access to data or derived results"; data deleted when the subscription ends. Over the plan's limit: HTTP 429; ≤ 30 calls/s on every plan. cactusTrade: one request per 1.5 s, Retry-After honoured, no redirect followed, the owner's key only in the `X-Finnhub-Token` header (never in a URL), refused for any other host. Finnhub notes never leave the instance (the learning hub uploads no notes); removing the key switches Finnhub off and deletes its notes. | **verified; may be switched on once the owner's API key is set** |

## FOMC dates

No machine-readable FOMC calendar exists: `www.federalreserve.gov/monetarypolicy/fomccalendars.htm`
is an HTML page (cactusTrade parses no HTML) and the Fed's feeds list (`/feeds/feeds.htm`)
offers none. The monetary feed carries an FOMC statement only after it is released (14:00
New York time on the meeting's last day), and the sources are read only while no watched
market is in session, so the statement used to arrive after the session it should have
marked (open question of 85.11).

**Fix (owner, 2026-12-03, D82): a dated table in the program**, `internal/domain/fomc.go`:
the second (decision) day of each scheduled meeting. A session whose event window
(24 hours before its close up to the close) holds 14:00 New York time of such a day is an
FOMC event day — shrink only (75 %), like every event day. The Knowledge page says
"FOMC dates need updating" once the table has no date more than 60 days ahead
(`fomcDatesNeedUpdate`); the table is then extended in a new build from the page below.

Read by hand (the coder, not cactusTrade), **2026-12-03**, GET with a generic User-Agent and
no contact, HTTP 200, 166 359 bytes, SHA-256
`b22c0e32754c5fcc34d5341505816526d44d3f1281a67ba7c49baea31b0f9915`; the page says
"Last Update: November 18, 2026" and "Each meeting date is tentative until confirmed at the
meeting immediately preceding it".

| Year | Meetings on the page | Decision days in the table |
|---|---|---|
| 2026 | Jan 27-28, Mar 17-18\*, Apr 28-29, Jun 16-17\*, Jul 28-29, Sep 15-16\*, Oct 27-28, Dec 8-9\* | Jan 28, Mar 18, Apr 29, Jun 17, Jul 29, Sep 16, Oct 28, Dec 9 |
| 2027 | Jan 26-27, Mar 16-17, Apr 27-28, Jun 8-9, Jul 27-28, Sep 14-15, Oct 26-27 ("Monetary Policy Strategy Meeting" noted beside it), Nov 16-17 | Jan 27, Mar 17, Apr 28, Jun 9, Jul 28, Sep 15, Oct 27, Nov 17 |
| 2028 | the page's note: "A two-day meeting is scheduled for January 25-26, 2028." | Jan 26 |

\* meetings with a Summary of Economic Projections. 2027 is published in full (eight
meetings; the last is in November). No unscheduled meeting or notation vote is in the table:
those are not known in advance, and the statement feed still records them.

CPI and the Employment Situation are scheduled in advance by BLS, once BLS is verified.

## To verify EDGAR and BLS

With the owner's contact set (an e-mail address the agencies can reach):

1. `curl -A "cactusTrade/<version> (<contact>)" https://www.sec.gov/robots.txt` and read
   `https://www.sec.gov/os/accessing-edgar-data` (fair access, rate) and
   `https://www.sec.gov/privacy` (automated access); fetch one `company_tickers.json`.
2. The same for `https://www.bls.gov/robots.txt`, BLS's usage policy page and one
   `bls.ics`; check its `DTSTART` and summary layout against `parseICS`.
3. Record the date, the robots rules and the terms here, and set the source's result in
   `domain.SourceTermsVerified` (code review, like any guardrail change).

## Default (2026-12-03)

The Federal Reserve source is on by default until an admin saves the sources (a saved off stays off). EDGAR and BLS stay off until verified with the owner's contact.
