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

// alertsAtOnce reports the user's choice to get alerts in their own e-mail at once instead of
// in the summary (R67 option; off by default).
func (s *Service) alertsAtOnce(ctx context.Context, userID string) bool {
	v, err := s.d.Store.Settings().Get(ctx, alertsNowKey(userID))
	return err == nil && v == "1"
}

// mailAlertNow e-mails an alert at once to the users who can see it, asked for alerts and
// chose to get them at once (the summary then leaves it out). Other events wait for the
// summary. Failures are logged.
func (s *Service) mailAlertNow(ctx context.Context, e domain.Event) {
	if domain.CategoryOf(e) != domain.NotifyAlerts {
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

// SendDigests sends the summaries that are due and returns how many were queued. A user's
// window always moves on when its interval has passed, with or without events, so an event
// waits at most one interval.
func (s *Service) SendDigests(ctx context.Context) (int, error) {
	users, err := s.d.Store.Users().List(ctx)
	if err != nil {
		return 0, fmt.Errorf("app.SendDigests: %w", err)
	}
	accts, err := s.d.Store.Accounts().List(ctx)
	if err != nil {
		return 0, fmt.Errorf("app.SendDigests: %w", err)
	}
	// who sees which account: its owner and the users it is shared with
	visible := map[string][]string{}
	names := map[string]string{}
	for _, a := range accts {
		names[a.ID] = a.Name
		visible[a.OwnerID] = append(visible[a.OwnerID], a.ID)
		shares, err := s.d.Store.Accounts().Shares(ctx, a.ID)
		if err != nil {
			return 0, fmt.Errorf("app.SendDigests: %w", err)
		}
		for _, sh := range shares {
			visible[sh.UserID] = append(visible[sh.UserID], a.ID)
		}
	}
	now := s.d.Clock.Now().UTC()
	sent := 0
	for _, u := range users {
		if ctx.Err() != nil {
			return sent, ctx.Err()
		}
		prefs := s.notifyPrefs(ctx, u.ID)
		if u.Disabled || u.PendingActivation || u.Email == "" || !slices.ContainsFunc(domain.NotifyCategories, func(c domain.NotifyCategory) bool { return prefs[c] }) {
			continue
		}
		last, ok := s.digestAt(ctx, u.ID)
		if !ok { // the first time: from now on, never the history
			s.setDigestAt(ctx, u.ID, now)
			continue
		}
		interval := s.notifyInterval(ctx, u.ID)
		alertsSent := s.alertsAtOnce(ctx, u.ID) // those went out at once already
		if now.Sub(last) < time.Duration(interval)*time.Minute {
			continue
		}
		evs, err := s.d.Store.Events().List(ctx, visible[u.ID], digestFetch)
		if err != nil {
			s.d.Log.WarnContext(ctx, "digest: reading events failed", "user", u.ID, "err", err)
			continue // the window stays: the next run tries again
		}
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
		if len(items) > 0 {
			more := max(0, len(items)-domain.MaxDigestItems)
			items = items[:len(items)-more] // the newest MaxDigestItems
			slices.Reverse(items)           // oldest first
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
