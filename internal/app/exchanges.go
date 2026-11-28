package app

import (
	"context"

	"github.com/albievan/cactustrade/internal/domain"
)

// ExchangesGuide is the Exchanges page (R53): every exchange, what cactusTrade does there
// through each platform, what account each platform needs, and the brokers researched for
// exchanges cactusTrade cannot trade yet. Facts only; today's sessions come from MarketStatus
// and the caller's accounts from Accounts.
type ExchangesGuide struct {
	Exchanges []domain.ExchangeInfo
	Platforms []domain.PlatformInfo
	Brokers   []domain.BrokerCandidate
}

// Exchanges returns the guide (viewer).
func (s *Service) Exchanges(_ context.Context, p Principal) (ExchangesGuide, error) {
	if err := s.authorize(p, domain.PermView); err != nil {
		return ExchangesGuide{}, err
	}
	return ExchangesGuide{
		Exchanges: domain.ExchangeGuide(),
		Platforms: domain.PlatformGuide(),
		Brokers:   domain.JSEBrokers(),
	}, nil
}
