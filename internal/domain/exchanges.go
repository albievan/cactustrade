package domain

// The Exchanges guide (R53, owner 2026-11-28): every exchange cactusTrade knows of, what it
// does there through each platform, and which broker account the owner needs for it. Facts
// only, kept next to the rules they describe (Tradable, T212Trading, Markets) and pinned by
// tests, so the page cannot claim more than the code does.

// ExchangeUse is what cactusTrade does on an exchange through one platform.
type ExchangeUse string

const (
	// UseTrades: the agent trades it (demo accounts; a real account only behind the gate).
	UseTrades ExchangeUse = "trades"
	// UsePractice: the agent trades it on practice (demo) accounts only.
	UsePractice ExchangeUse = "practice"
	// UseView: holdings there are shown; cactusTrade never trades through this platform.
	UseView ExchangeUse = "view"
)

// ExchangePlatform is one platform's use of an exchange.
type ExchangePlatform struct {
	Platform Platform
	Use      ExchangeUse
	Note     string
}

// ExchangeInfo is one exchange in the guide.
type ExchangeInfo struct {
	Code      string // e.g. "LSE", "JSE"
	Name      string // e.g. "London Stock Exchange"
	Country   string
	Currency  string // quote currency as cactusTrade sees it, e.g. "GBX (pence)"
	Market    Market // the calendar market; "" when cactusTrade has no calendar for it
	Platforms []ExchangePlatform
	Note      string
}

// Tradable reports whether the agent can trade the exchange through any platform.
func (e ExchangeInfo) Tradable() bool {
	for _, p := range e.Platforms {
		if p.Use == UseTrades || p.Use == UsePractice {
			return true
		}
	}
	return false
}

// PlatformInfo says what account and key a platform needs and what cactusTrade does with it.
type PlatformInfo struct {
	Platform Platform
	Use      ExchangeUse // the most cactusTrade does through it
	Account  string      // the account to open
	Key      string      // the key cactusTrade needs, and where it is entered
	Docs     string      // the broker's API documentation
}

// BrokerCandidate is a broker that offers an exchange cactusTrade cannot trade yet (research
// for the owner; nothing here is connected).
type BrokerCandidate struct {
	Exchange string // e.g. "JSE"
	Name     string
	Shares   string // "real shares", "CFDs only", …
	API      string // the trading API, or "none"
	Demo     string // demo / paper environment
	Who      string // who can open an account
	Fit      string // how well it would fit cactusTrade
	URL      string // the source checked
	Checked  string // date checked, YYYY-MM-DD
}

// PlatformGuide lists the platforms in Platforms order.
func PlatformGuide() []PlatformInfo {
	return []PlatformInfo{
		{
			Platform: PlatformEtoro, Use: UseTrades,
			Account: "An eToro account (a virtual/demo portfolio comes with it).",
			Key:     "eToro Public API keys per account under Setup → Platform accounts: demo keys for practice; a real key with Write permission only for an account allowed real trading (behind the real-trading gate).",
			Docs:    "https://api-portal.etoro.com/",
		},
		{
			Platform: PlatformTrading212, Use: UsePractice,
			Account: "A Trading 212 Invest or Stocks ISA account (its practice account is used); orders only in the account's own currency.",
			Key:     "A practice API key with Orders execute and the read permissions, under Setup → Platform accounts; a real Trading 212 account is view-only.",
			Docs:    "https://docs.trading212.com/",
		},
		{
			Platform: PlatformSaxo, Use: UseView,
			Account: "A Saxo account.",
			Key:     "Saxo OpenAPI app sign-in under Setup → Platform accounts; holdings are shown, nothing is traded.",
			Docs:    "https://www.developer.saxo/openapi/learn",
		},
		{
			Platform: PlatformTiger, Use: UseView,
			Account: "A Tiger Brokers account.",
			Key:     "Tiger OpenAPI keys under Setup → Platform accounts; holdings are shown, nothing is traded.",
			Docs:    "https://docs-en.itigerup.com/",
		},
	}
}

// ExchangeGuide lists the exchanges: the supported markets first (Markets order), then the
// ones cactusTrade cannot trade yet.
func ExchangeGuide() []ExchangeInfo {
	view := func(n string) []ExchangePlatform {
		return []ExchangePlatform{
			{Platform: PlatformSaxo, Use: UseView, Note: n},
			{Platform: PlatformTiger, Use: UseView, Note: n},
		}
	}
	return []ExchangeInfo{
		{
			Code: "LSE", Name: "London Stock Exchange", Country: "United Kingdom", Currency: "GBX (pence)", Market: MarketLSE,
			Platforms: append([]ExchangePlatform{
				{Platform: PlatformEtoro, Use: UseTrades, Note: "Symbols end in .L, e.g. BARC.L."},
				{Platform: PlatformTrading212, Use: UsePractice, Note: "On a GBP practice account."},
			}, view("When the broker offers the share.")...),
		},
		{
			Code: "NYSE/NASDAQ", Name: "New York Stock Exchange and NASDAQ", Country: "United States", Currency: "USD", Market: MarketNYSE,
			Platforms: append([]ExchangePlatform{
				{Platform: PlatformEtoro, Use: UseTrades, Note: "Plain tickers, e.g. AAPL."},
				{Platform: PlatformTrading212, Use: UsePractice, Note: "On a USD practice account."},
			}, view("When the broker offers the share.")...),
		},
		{
			Code: "ASX", Name: "Australian Securities Exchange", Country: "Australia", Currency: "AUD", Market: MarketASX,
			Platforms: append([]ExchangePlatform{
				{Platform: PlatformEtoro, Use: UseTrades, Note: "Symbols end in .ASX, e.g. CBA.ASX; only shares eToro offers as real shares."},
			}, view("When the broker offers the share.")...),
		},
		{
			Code: "JSE", Name: "Johannesburg Stock Exchange", Country: "South Africa", Currency: "ZAc (cents)",
			Platforms: []ExchangePlatform{
				{Platform: PlatformSaxo, Use: UseView, Note: "Saxo lists JSE cash shares, but not for South African residents (since 2024); holdings only here."},
			},
			Note: "Not traded by cactusTrade: eToro and Trading 212 do not offer JSE shares (checked 2026-11-28). Trading it needs a broker with a trading API (see the brokers below), a JSE calendar, ZAc prices and the owner's written consent to extend the money rules (CLAUDE.md §2).",
		},
	}
}

// JSEBrokers is the owner's JSE research (2026-11-28, R53): brokers that offer Johannesburg
// shares, with what is known about their trading APIs. "(unconfirmed)" marks what could not
// be checked on the broker's own pages. None is connected; connecting one needs an adapter,
// a JSE calendar and the owner's written consent to extend CLAUDE.md §2.
func JSEBrokers() []BrokerCandidate {
	const d = "2026-11-28"
	return []BrokerCandidate{
		{
			Exchange: "JSE", Name: "IG (IG International / IG UK)", Checked: d, URL: "https://www.ig.com/za/trade-south-african-share",
			Shares: "CFDs only on 180+ JSE shares (not the shares themselves); commission 0.20%, min ZAR 100.",
			API:    "Yes: REST and streaming API for any IG account (labs.ig.com); trading JSE share CFDs through it is unconfirmed: test on demo first.",
			Demo:   "Yes (CFD demo account).",
			Who:    "South Africans via IG International (IG South Africa no longer opens accounts); UK residents via IG UK.",
			Fit:    "Best API fit, but CFDs are margined: a long would not be a real share (needs your decision on rule §2.3) and leverage 1 must be kept by sizing to cash.",
		},
		{
			Exchange: "JSE", Name: "Saxo", Checked: d, URL: "https://home.saxo/en-gb/rates-and-conditions/stocks/trading-conditions",
			Shares: "Real JSE shares (and CFDs); 0.25% securities transfer tax on buys.",
			API:    "Yes: OpenAPI (REST + streaming); live keys for retail clients once funded (developer.saxo).",
			Demo:   "Yes (free SIM environment).",
			Who:    "Not South African residents (onboarding stopped 2024); UK clients via Saxo UK, but whether JSE is enabled there is unconfirmed: ask Saxo in writing.",
			Fit:    "Best real-share fit, and cactusTrade already reads Saxo accounts (sign-in exists); needs an order adapter.",
		},
		{
			Exchange: "JSE", Name: "mystocks.africa", Checked: d, URL: "https://partners.mystocks.africa/partners/docs/api-reference",
			Shares: "Real shares on African exchanges incl. JSE via local brokers, settled in USD (unconfirmed).",
			API:    "Partner REST API (place, change, cancel orders; streaming) with a free sandbox; built for partners, not individuals.",
			Demo:   "Sandbox (delayed prices).",
			Who:    "Online sign-up, many countries (unconfirmed); individual API access unconfirmed.",
			Fit:    "Possible later pilot only: young provider, partner-oriented, licensing statements inconsistent.",
		},
		{
			Exchange: "JSE", Name: "Interactive Brokers", Checked: d, URL: "https://www.interactivebrokers.com/",
			Shares: "Probably not: JSE reportedly not enabled for retail accounts (unconfirmed; IBKR's pages could not be checked).",
			API:    "TWS / Gateway API, Client Portal REST, FIX; paper trading.",
			Demo:   "Yes (paper account).",
			Who:    "South African and UK residents (unconfirmed).",
			Fit:    "Only if IBKR confirms JSE access in writing.",
		},
		{
			Exchange: "JSE", Name: "GT247 / Scope Markets", Checked: d, URL: "https://www.financemagnates.com/forex/brokers/scope-prime-wants-to-exploit-gap-left-by-ig-in-south-africa-and-adds-jse-cfds/",
			Shares: "CFDs on JSE shares.",
			API:    "MetaTrader 5 only; no REST API found.",
			Demo:   "MT5 demo.",
			Who:    "South Africa.",
			Fit:    "Poor: needs a Windows MetaTrader bridge, which does not fit a container app.",
		},
		{
			Exchange: "JSE", Name: "EasyEquities, Standard Bank, FNB, Absa, PSG, Investec, Sanlam", Checked: d, URL: "https://www.standardbank.co.za/ost",
			Shares: "Real JSE shares.",
			API:    "None: web and app only (Investec's API is banking, not share trading).",
			Demo:   "No.",
			Who:    "South African residents.",
			Fit:    "Cannot be connected: no trading API (scraping would break their terms).",
		},
	}
}
