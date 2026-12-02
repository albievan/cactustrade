package app

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// E-mail summaries (R67, owner 2026-12-01: "only send emails every 5 minutes as one email
// summary as html and make it look professional. User can set the email interval"). Events
// are no longer mailed one by one: SendDigests runs every few seconds and, for each user whose
// interval has passed, gathers the stored events they asked for since their last summary
// into one mail (plain text and HTML). The window is kept per user in the settings, so a
// restart neither loses nor repeats events. Account mails (reset links, invitations,
// statements) are not summaries: they still go at once.

func notifyIntervalKey(userID string) string { return "user." + userID + ".notify_interval" }
func alertsNowKey(userID string) string      { return "user." + userID + ".alerts_now" }

// alertsAtOnce reports whether the user gets alerts in their own e-mail at once instead of in
// the summary. On unless the user switched it off (R73, owner 2026-12-02: "events must be
// sent as soon as it happens"; R67 had it off by default).
func (s *Service) alertsAtOnce(ctx context.Context, userID string) bool {
	v, err := s.d.Store.Settings().Get(ctx, alertsNowKey(userID))
	return err != nil || v != "0"
}

// mailAlertNow e-mails an alert at once to the users who can see it, asked for alerts and
// chose to get them at once (the summary then leaves it out). Other events wait for the
// summary. Failures are logged.
func (s *Service) mailAlertNow(ctx context.Context, e domain.Event) {
	if domain.CategoryOf(e) != domain.NotifyAlerts || mailedDirectly[e.Kind] {
		return
	}
	users, err := s.eventAudience(ctx, e)
	if err != nil {
		s.d.Log.WarnContext(ctx, "alert e-mail: finding the users failed", "event", e.Kind, "err", err)
		return
	}
	name := ""
	if e.AccountID != "" {
		if a, err := s.d.Store.Accounts().Get(ctx, e.AccountID); err == nil {
			name = a.Name
		}
	}
	for _, u := range users {
		if u.Disabled || u.PendingActivation || u.Email == "" || !s.notifyPrefs(ctx, u.ID)[domain.NotifyAlerts] || !s.alertsAtOnce(ctx, u.ID) {
			continue
		}
		d := domain.Digest{
			Username: u.Username, From: e.At, To: e.At, Items: []domain.DigestItem{{Event: e, AccountName: name}},
			AppURL: s.cfg.PublicURL, Interval: s.notifyInterval(ctx, u.ID), AlertsNow: true,
		}
		subject, text, html, err := d.Render()
		if err != nil {
			s.d.Log.ErrorContext(ctx, "alert e-mail: rendering failed", "user", u.ID, "err", err)
			continue
		}
		now := s.d.Clock.Now().UTC()
		m := domain.OutboxMail{Mail: domain.Mail{ID: s.d.Random.ID(), To: u.Email, Subject: subject, Body: text, HTML: html}, CreatedAt: now, NextAt: now}
		if err := s.d.Store.Outbox().Enqueue(ctx, m); err != nil {
			s.d.Log.ErrorContext(ctx, "alert e-mail: outbox write failed", "user", u.ID, "err", err)
		}
	}
}

// mailedDirectly is the alerts that are already e-mailed at once to everyone concerned by
// their own mail (real-money arming and disarming, a data reset): no second alert mail.
var mailedDirectly = map[string]bool{"real.armed": true, "real.disarmed": true, "data.reset": true}

// eventAudience is the users who see an event: its account's owner and the users it is
// shared with, or for a system-wide event the administrators.
func (s *Service) eventAudience(ctx context.Context, e domain.Event) ([]domain.User, error) {
	if e.AccountID == "" {
		all, err := s.d.Store.Users().List(ctx)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(all, func(u domain.User) bool { return !u.Role.Allows(domain.PermManageSettings) }), nil
	}
	a, err := s.d.Store.Accounts().Get(ctx, e.AccountID)
	if err != nil {
		return nil, err
	}
	ids := []string{a.OwnerID}
	shares, err := s.d.Store.Accounts().Shares(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	for _, sh := range shares {
		ids = append(ids, sh.UserID)
	}
	var out []domain.User
	for _, id := range ids {
		if u, err := s.d.Store.Users().Get(ctx, id); err == nil {
			out = append(out, u)
		}
	}
	return out, nil
}
func digestKey(userID string) string { return "user." + userID + ".digest_at" }

// digestFetch is how many of a user's newest events one summary looks at.
const digestFetch = 500

// notifyInterval is the user's summary interval in minutes (the default when never set or
// unreadable).
func (s *Service) notifyInterval(ctx context.Context, userID string) int {
	v, err := s.d.Store.Settings().Get(ctx, notifyIntervalKey(userID))
	if err != nil {
		return domain.DefaultNotifyInterval
	}
	n, err := strconv.Atoi(v)
	if err != nil || domain.ValidateNotifyInterval(n) != nil {
		return domain.DefaultNotifyInterval
	}
	return n
}

// digestScope is who sees which account (its owner and the users it is shared with) and the
// accounts' names.
func (s *Service) digestScope(ctx context.Context) (visible map[string][]string, names map[string]string, err error) {
	accts, err := s.d.Store.Accounts().List(ctx)
	if err != nil {
		return nil, nil, err
	}
	visible, names = map[string][]string{}, map[string]string{}
	for _, a := range accts {
		names[a.ID] = a.Name
		visible[a.OwnerID] = append(visible[a.OwnerID], a.ID)
		shares, err := s.d.Store.Accounts().Shares(ctx, a.ID)
		if err != nil {
			return nil, nil, err
		}
		for _, sh := range shares {
			visible[sh.UserID] = append(visible[sh.UserID], a.ID)
		}
	}
	return visible, names, nil
}

// digestUser reports whether a user gets summaries at all: active, with an address and at
// least one kind of update chosen.
func digestUser(u domain.User, prefs domain.NotifyPrefs) bool {
	return !u.Disabled && !u.PendingActivation && u.Email != "" &&
		slices.ContainsFunc(domain.NotifyCategories, func(c domain.NotifyCategory) bool { return prefs[c] })
}

// digestItems is the updates of a user's next summary: the events they see and asked for
// after last and up to now, oldest first (alerts left out when they go at once).
func (s *Service) digestItems(ctx context.Context, u domain.User, prefs domain.NotifyPrefs, last, now time.Time,
	visible map[string][]string, names map[string]string,
) ([]domain.DigestItem, error) {
	evs, err := s.d.Store.Events().List(ctx, visible[u.ID], digestFetch)
	if err != nil {
		return nil, err
	}
	alertsSent := s.alertsAtOnce(ctx, u.ID) // those went out at once already
	var items []domain.DigestItem
	for _, e := range evs { // newest first
		cat := domain.CategoryOf(e)
		if !e.At.After(last) || e.At.After(now) || !prefs[cat] || (alertsSent && cat == domain.NotifyAlerts) {
			continue
		}
		if e.AccountID == "" && !u.Role.Allows(domain.PermManageSettings) {
			continue // system-wide events go to administrators only
		}
		items = append(items, domain.DigestItem{Event: e, AccountName: names[e.AccountID]})
	}
	slices.Reverse(items) // oldest first
	return items, nil
}

// SendDigests sends the summaries that are due and returns how many were queued. A user's
// window always moves on when its interval has passed, with or without events, so an event
// waits at most one interval.
func (s *Service) SendDigests(ctx context.Context) (int, error) {
	users, err := s.d.Store.Users().List(ctx)
	if err != nil {
		return 0, fmt.Errorf("app.SendDigests: %w", err)
	}
	visible, names, err := s.digestScope(ctx)
	if err != nil {
		return 0, fmt.Errorf("app.SendDigests: %w", err)
	}
	now := s.d.Clock.Now().UTC()
	sent := 0
	for _, u := range users {
		if ctx.Err() != nil {
			return sent, ctx.Err()
		}
		prefs := s.notifyPrefs(ctx, u.ID)
		if !digestUser(u, prefs) {
			continue
		}
		last, ok := s.digestAt(ctx, u.ID)
		if !ok { // the first time: from now on, never the history
			s.setDigestAt(ctx, u.ID, now)
			continue
		}
		interval := s.notifyInterval(ctx, u.ID)
		if now.Sub(last) < time.Duration(interval)*time.Minute {
			continue
		}
		items, err := s.digestItems(ctx, u, prefs, last, now, visible, names)
		if err != nil {
			s.d.Log.WarnContext(ctx, "digest: reading events failed", "user", u.ID, "err", err)
			continue // the window stays: the next run tries again
		}
		if len(items) > 0 {
			more := max(0, len(items)-domain.MaxDigestItems)
			items = items[more:] // the newest MaxDigestItems
			d := domain.Digest{Username: u.Username, From: last, To: now, Items: items, More: more, AppURL: s.cfg.PublicURL, Interval: interval}
			subject, text, html, err := d.Render()
			if err != nil {
				s.d.Log.ErrorContext(ctx, "digest: rendering failed", "user", u.ID, "err", err)
				continue
			}
			m := domain.OutboxMail{Mail: domain.Mail{ID: s.d.Random.ID(), To: u.Email, Subject: subject, Body: text, HTML: html}, CreatedAt: now, NextAt: now}
			if err := s.d.Store.Outbox().Enqueue(ctx, m); err != nil {
				s.d.Log.ErrorContext(ctx, "digest: outbox write failed", "user", u.ID, "err", err)
				continue // the window stays: the next run tries again
			}
			sent++
		}
		s.setDigestAt(ctx, u.ID, now)
	}
	return sent, nil
}

// PendingSummary is a summary e-mail being gathered for a user: the updates so far and when it
// goes (R73).
type PendingSummary struct {
	UserID, Username, Email string
	IntervalMinutes         int
	Queued                  int       // updates gathered so far
	NextAt                  time.Time // when the summary is due (sent then if anything was gathered)
}

// PendingSummaries lists, per user who gets summaries, the updates gathered since their last
// summary and when the next one is due (admin).
func (s *Service) PendingSummaries(ctx context.Context, p Principal) ([]PendingSummary, error) {
	if err := s.authorize(p, domain.PermManageSettings); err != nil {
		return nil, err
	}
	users, err := s.d.Store.Users().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("app.PendingSummaries: %w", err)
	}
	visible, names, err := s.digestScope(ctx)
	if err != nil {
		return nil, fmt.Errorf("app.PendingSummaries: %w", err)
	}
	now := s.d.Clock.Now().UTC()
	out := []PendingSummary{}
	for _, u := range users {
		prefs := s.notifyPrefs(ctx, u.ID)
		if !digestUser(u, prefs) {
			continue
		}
		interval := s.notifyInterval(ctx, u.ID)
		ps := PendingSummary{UserID: u.ID, Username: u.Username, Email: u.Email, IntervalMinutes: interval}
		last, ok := s.digestAt(ctx, u.ID)
		if !ok {
			last = now // the first summary window starts with the next run
		}
		ps.NextAt = last.Add(time.Duration(interval) * time.Minute)
		if ok {
			items, err := s.digestItems(ctx, u, prefs, last, now, visible, names)
			if err != nil {
				return nil, fmt.Errorf("app.PendingSummaries: %w", err)
			}
			ps.Queued = len(items)
		}
		out = append(out, ps)
	}
	return out, nil
}

func (s *Service) digestAt(ctx context.Context, userID string) (time.Time, bool) {
	v, err := s.d.Store.Settings().Get(ctx, digestKey(userID))
	if err != nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	return t, err == nil
}

func (s *Service) setDigestAt(ctx context.Context, userID string, at time.Time) {
	if err := s.d.Store.Settings().Set(ctx, digestKey(userID), at.UTC().Format(time.RFC3339Nano), at); err != nil {
		s.d.Log.WarnContext(ctx, "digest: saving the window failed", "user", userID, "err", err)
	}
}
