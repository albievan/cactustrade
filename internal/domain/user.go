package domain

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// User is a person who signs in to the web UI.
type User struct {
	ID           string
	Username     string
	Role         Role
	PasswordHash string
	Disabled     bool
	// MustChangePassword is set on the built-in default administrator (admin/admin): until
	// the password is changed, the account can do nothing but change it or sign out.
	MustChangePassword bool
	// Email is where notifications and password-reset links go ("" = none). Not unique: several
	// users may share an address (OD43).
	Email string
	// FirstName and LastName are the person's names (1–64 characters each, ValidatePersonName);
	// required for a new user, "" on users created before they existed (OD48).
	FirstName string
	LastName  string
	// PendingActivation marks an invited user who has not chosen a password yet: they cannot
	// sign in until they use their invitation (or a reset) link, and they do not count as an
	// enabled admin for the last-admin rule (OD41, OD49).
	PendingActivation bool
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// Password length bounds. Long passphrases are encouraged; the upper bound only stops
// hashing abuse.
const (
	MinPasswordLen = 12
	MaxPasswordLen = 128
)

// The built-in administrator created on first start when no user exists. Its password must
// be changed at first sign-in (User.MustChangePassword) before anything else is allowed.
const (
	DefaultAdminUsername = "admin"
	DefaultAdminPassword = "admin"
)

var usernameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

// NormalizeUsername lower-cases and trims a username.
func NormalizeUsername(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// ValidateUsername checks a normalised username: 2–32 of a-z 0-9 . _ - starting alphanumeric.
func ValidateUsername(s string) error {
	if !usernameRE.MatchString(s) {
		return Invalid("username", "2-32 characters: a-z, 0-9, '.', '_' or '-', starting with a letter or digit")
	}
	return nil
}

// ValidatePassword checks length (in characters) and that it is not the username.
func ValidatePassword(password, username string) error {
	n := utf8.RuneCountInString(password)
	switch {
	case n < MinPasswordLen:
		return Invalid("password", "must be at least 12 characters")
	case n > MaxPasswordLen:
		return Invalid("password", "must be at most 128 characters")
	case strings.EqualFold(strings.TrimSpace(password), username):
		return Invalid("password", "must not be the username")
	}
	return nil
}

// MaxPersonNameLen is the longest first or last name, in characters.
const MaxPersonNameLen = 64

// NormalizePersonName trims a first or last name.
func NormalizePersonName(s string) string { return strings.TrimSpace(s) }

// ValidatePersonName checks a first or last name after trimming: 1–64 characters, valid
// UTF-8, no control characters (no CR, LF or tab: a name goes into mail bodies) and no
// invisible format characters (Unicode Cf: bidi overrides such as U+202E, zero-width spaces
// and joiners such as U+200B, C30), which could make a name in a mail or the Users page read
// as something else. "" is refused: a caller for whom a name is optional skips the check when
// it is empty.
func ValidatePersonName(field, s string) error {
	s = NormalizePersonName(s)
	switch n := utf8.RuneCountInString(s); {
	case n == 0:
		return Invalid(field, "is required")
	case n > MaxPersonNameLen:
		return Invalid(field, "must be at most 64 characters")
	case !utf8.ValidString(s):
		return Invalid(field, "must be text")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return Invalid(field, "must not contain line breaks, tabs or other control characters")
		}
		if unicode.Is(unicode.Cf, r) {
			return Invalid(field, "must not contain invisible formatting characters (such as text-direction marks or zero-width spaces)")
		}
	}
	return nil
}

// FullName is "First Last" from the names that are set ("" when neither is).
func (u User) FullName() string {
	return strings.TrimSpace(u.FirstName + " " + u.LastName)
}

// SameEmail reports whether two addresses are the same, ignoring surrounding space and case.
func SameEmail(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// MaskEmail hides most of an address for audit lines and notices: "alice@example.com" →
// "a***@example.com". "" stays "", and something without an '@' becomes "***".
func MaskEmail(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	at := strings.LastIndexByte(addr, '@')
	if at < 0 {
		return "***"
	}
	local, host := addr[:at], addr[at+1:]
	if local == "" {
		return "***@" + host
	}
	r, _ := utf8.DecodeRuneInString(local)
	return string(r) + "***@" + host
}

// NewUserCredential decides how a new user gets a password (OD41): a password the admin
// typed is set as given (no invitation); without one, a user with an e-mail address on a
// server whose account e-mails work is invited to choose their own; otherwise a password is
// required and the error says why no invitation can be sent. The password itself is checked
// separately (ValidatePassword).
func NewUserCredential(password, email string, mailAvailable bool) (invite bool, err error) {
	switch {
	case password != "":
		return false, nil
	case strings.TrimSpace(email) == "":
		return false, Invalid("password", "is required: the user has no e-mail address, so no invitation can be sent")
	case !mailAvailable:
		return false, Invalid("password", "is required: invitations by e-mail are off on this server")
	}
	return true, nil
}
