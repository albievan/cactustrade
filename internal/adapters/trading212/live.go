package trading212

import (
	"context"
	"fmt"

	"github.com/albievan/cactustrade/internal/domain"
)

// LiveReader reads a REAL Trading 212 account (PLAN R65.2, R97 97.15): the account summary and
// positions, the active orders, the instrument list and the order history, on the live host,
// through the client's allowlisted GETs only. It has no method that changes anything, and the
// client's changes stay practice-only (mutate refuses a real account before its keys are
// read), so nothing here can place, cancel or change an order (TestT212LiveReadsGETOnly). It
// is for the owner's read-only live probe (R65.3): cactusTrade does not trade a real Trading
// 212 account (D41 g until R97 97.16 on).
type LiveReader struct{ c *Client }

// Live returns the client's reader of real Trading 212 accounts.
func (c *Client) Live() LiveReader { return LiveReader{c: c} }

// live is the real Trading 212 account in ctx; anything else is refused before any request (a
// practice account is read through the client's own methods, on the demo host).
func live(ctx context.Context) (domain.Account, error) {
	a, err := account(ctx)
	if err != nil {
		return domain.Account{}, err
	}
	if a.Mode != domain.ModeReal {
		return domain.Account{}, fmt.Errorf("%s is not a real Trading 212 account (a live read reads the live host): %w", a.Name, domain.ErrInvalid)
	}
	return a, nil
}

// Account reads the real account's summary and positions.
func (l LiveReader) Account(ctx context.Context) (domain.T212Account, error) {
	if _, err := live(ctx); err != nil {
		return domain.T212Account{}, err
	}
	return l.c.readAccount(ctx)
}

// Instruments reads the instrument list as the real account sees it.
func (l LiveReader) Instruments(ctx context.Context) ([]domain.T212Instrument, error) {
	if _, err := live(ctx); err != nil {
		return nil, err
	}
	return l.c.readInstruments(ctx)
}

// OpenOrders lists the real account's active orders.
func (l LiveReader) OpenOrders(ctx context.Context) ([]domain.BrokerOrder, error) {
	if _, err := live(ctx); err != nil {
		return nil, err
	}
	return l.c.readOpenOrders(ctx)
}

// History reads one page of the real account's order history.
func (l LiveReader) History(ctx context.Context, ticker, cursor string) (domain.T212HistoryPage, error) {
	if _, err := live(ctx); err != nil {
		return domain.T212HistoryPage{}, err
	}
	return l.c.readHistory(ctx, ticker, cursor)
}
