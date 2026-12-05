package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// DeployCheck says whether a new version may be deployed now (R58, D50): no account may be
// trading. An account is trading when an order of ours (share or crypto) is not final yet, or
// when its agent runs and either a market of its watchlist is in session or it holds an open
// position, or when its crypto agent (R96, D94) runs and either the crypto session is open or
// it holds an open crypto position. A stopped, paused or killed agent with nothing in flight
// does not hold a deploy back.
type DeployCheck struct {
	Busy    bool
	Reasons []string // one line per account that holds the deploy back
	Checked int      // accounts looked at
}

// CheckDeploy runs the deploy check against the database and the market calendar, without a
// running server or any broker call (the `cactustrade deploy-check` command, run by
// deploy.sh --upgrade inside the running container). Anything it cannot read counts as
// trading (fail closed, CLAUDE.md §2.6).
func CheckDeploy(ctx context.Context, store ports.Store, cal ports.MarketCalendar, clock ports.Clock) (DeployCheck, error) {
	s := &Service{d: Deps{Store: store, Calendar: cal, Clock: clock, Log: slog.New(slog.DiscardHandler)}}
	return s.deployCheck(ctx)
}

func (s *Service) deployCheck(ctx context.Context) (DeployCheck, error) {
	as, err := s.d.Store.Accounts().List(ctx)
	if err != nil {
		return DeployCheck{}, fmt.Errorf("app.CheckDeploy: reading the accounts: %w", err)
	}
	now := s.d.Clock.Now()
	var out DeployCheck
	for _, a := range as {
		if !a.Agentable() {
			continue
		}
		out.Checked++
		if why := s.accountTrading(ctx, a, now); why != "" {
			out.Busy = true
			out.Reasons = append(out.Reasons, fmt.Sprintf("%s (%s): %s", a.Name, a.ID, why))
		}
	}
	return out, nil
}

// accountTrading says why the account is trading now ("" = it is not).
func (s *Service) accountTrading(ctx context.Context, a domain.Account, now time.Time) string {
	os, err := s.d.Store.Orders().ListOpen(ctx, a.ID)
	switch {
	case err != nil:
		return "its orders cannot be read"
	case len(os) > 0:
		why := fmt.Sprintf("%d order%s still in flight", len(os), plural(len(os)))
		if n := countCrypto(os); n > 0 {
			why += fmt.Sprintf(" (%d crypto)", n)
		}
		return why
	}
	st, err := s.readAgentState(ctx, a.ID)
	if err != nil {
		return "its agent's state cannot be read"
	}
	if st == domain.AgentRunning {
		if why := s.shareAgentTrading(ctx, a, now); why != "" {
			return why
		}
	}
	if a.OnPlatform() == domain.PlatformTrading212 {
		return "" // no crypto agent on Trading 212
	}
	cst, err := s.readAgentStateOf(ctx, a.ID, domain.AgentCrypto)
	switch {
	case err != nil:
		return "its crypto agent's state cannot be read"
	case cst != domain.AgentRunning:
		return ""
	}
	return s.cryptoAgentTrading(ctx, a, now)
}

// countCrypto counts the crypto orders among os.
func countCrypto(os []domain.Order) int {
	n := 0
	for _, o := range os {
		if o.Asset.Crypto() {
			n++
		}
	}
	return n
}

// cryptoAgentTrading says why the account's running crypto agent is trading now ("" = it is
// not): it holds an open crypto position, or the crypto session is open. What cannot be read
// counts as trading.
func (s *Service) cryptoAgentTrading(ctx context.Context, a domain.Account, now time.Time) string {
	ps, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID)
	if err != nil {
		return "the crypto agent is running and its positions cannot be read"
	}
	n := 0
	for _, p := range ps {
		if p.Asset.Crypto() || !p.Asset.Known() {
			n++
		}
	}
	if n > 0 {
		return fmt.Sprintf("the crypto agent is running with %d open crypto position%s", n, plural(n))
	}
	for _, m := range domain.CryptoMarkets {
		if s.d.Calendar == nil {
			return "the crypto agent is running and there is no market calendar"
		}
		open, closeAt, trading, err := s.d.Calendar.Session(m, now)
		switch {
		case err != nil:
			return fmt.Sprintf("the crypto agent is running and the %s session cannot be read", m)
		case trading && !now.Before(open) && now.Before(closeAt):
			return fmt.Sprintf("the crypto agent is running and the %s session is open until %s UTC", m, closeAt.UTC().Format("15:04"))
		}
	}
	return ""
}

// shareAgentTrading says why the account's running share agent is trading now ("" = it is
// not): it holds an open position, or a market of its watchlist is in session.
func (s *Service) shareAgentTrading(ctx context.Context, a domain.Account, now time.Time) string {
	ps, err := s.d.Store.AgentPositions().ListOpen(ctx, a.ID)
	switch {
	case err != nil:
		return "the agent is running and its positions cannot be read"
	case len(ps) > 0:
		return fmt.Sprintf("the agent is running with %d open position%s", len(ps), plural(len(ps)))
	}
	wl, err := s.d.Store.Watchlist().List(ctx, a.ID)
	if err != nil {
		return "the agent is running and its watchlist cannot be read"
	}
	var markets []domain.Market
	for _, w := range wl {
		if m := w.Instrument.Market; !slices.Contains(markets, m) {
			markets = append(markets, m)
		}
	}
	slices.Sort(markets)
	for _, m := range markets {
		if s.d.Calendar == nil {
			return "the agent is running and there is no market calendar"
		}
		open, closeAt, trading, err := s.d.Calendar.Session(m, now)
		switch {
		case err != nil:
			return fmt.Sprintf("the agent is running and %s's session cannot be read", m)
		case trading && !now.Before(open) && now.Before(closeAt):
			return fmt.Sprintf("the agent is running and %s is open until %s UTC", m, closeAt.UTC().Format("15:04"))
		}
	}
	return ""
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
