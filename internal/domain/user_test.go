package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestValidatePersonName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		ok   bool
	}{
		{"empty", "", false},
		{"blank", "   ", false},
		{"one letter", "A", true},
		{"trimmed", "  Alice  ", true},
		{"64 runes", strings.Repeat("é", 64), true},
		{"65 runes", strings.Repeat("é", 65), false},
		{"64 runes plus spaces", "  " + strings.Repeat("a", 64) + "  ", true},
		{"CR", "Al\rice", false},
		{"LF", "Al\nice", false},
		{"CRLF injection", "Alice\r\nBcc: x@y.z", false},
		{"tab", "Al\tice", false},
		{"NUL", "Al\x00ice", false},
		{"DEL", "Al\x7fice", false},
		{"unicode letters", "Zoë Ångström-Ōno", true},
		{"cjk", "山田", true},
		{"apostrophe and space", "Mary O'Brien", true},
		{"invalid utf8", "Al\xffice", false},
		// C30: invisible format characters (Unicode Cf)
		{"right-to-left override U+202E", "Al\u202Eecila", false},
		{"zero-width space U+200B", "Al\u200Bice", false},
		{"zero-width joiner U+200D", "Al\u200Dice", false},
		{"byte order mark U+FEFF", "\uFEFFAlice", false},
		{"left-to-right mark U+200E", "Alice\u200E", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePersonName("firstName", tt.in)
			if (err == nil) != tt.ok {
				t.Fatalf("ValidatePersonName(%q) = %v, want ok=%v", tt.in, err, tt.ok)
			}
			var ve *ValidationError
			if err != nil && (!errors.Is(err, ErrInvalid) || !errors.As(err, &ve) || ve.Field != "firstName") {
				t.Fatalf("error = %#v, want a firstName validation error", err)
			}
		})
	}
	if NormalizePersonName("  Bob ") != "Bob" {
		t.Fatal("normalize")
	}
}

func TestFullName(t *testing.T) {
	tests := []struct {
		first, last, want string
	}{
		{"", "", ""},
		{"Alice", "", "Alice"},
		{"", "Smith", "Smith"},
		{"Alice", "Smith", "Alice Smith"},
	}
	for _, tt := range tests {
		if got := (User{FirstName: tt.first, LastName: tt.last}).FullName(); got != tt.want {
			t.Errorf("FullName(%q, %q) = %q, want %q", tt.first, tt.last, got, tt.want)
		}
	}
}

func TestSameEmail(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"bob@example.com", "bob@example.com", true},
		{"Bob@Example.COM", "bob@example.com", true},
		{" bob@example.com ", "bob@example.com", true},
		{"", "", true},
		{"bob@example.com", "", false},
		{"bob@example.com", "rob@example.com", false},
		{"bob@example.com", "bob@example.org", false},
	}
	for _, tt := range tests {
		if got := SameEmail(tt.a, tt.b); got != tt.want {
			t.Errorf("SameEmail(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestMaskEmail(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"alice@example.com", "a***@example.com"},
		{" alice@example.com ", "a***@example.com"},
		{"a@example.com", "a***@example.com"},
		{"élise@example.fr", "é***@example.fr"},
		{"", ""},
		{"nope", "***"},
		{"@example.com", "***@example.com"},
	}
	for _, tt := range tests {
		if got := MaskEmail(tt.in); got != tt.want {
			t.Errorf("MaskEmail(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if strings.Contains(MaskEmail(tt.in), "alice") {
			t.Errorf("MaskEmail(%q) leaks the local part", tt.in)
		}
	}
}

func TestNewUserCredential(t *testing.T) {
	tests := []struct {
		name          string
		password      string
		email         string
		mailAvailable bool
		wantInvite    bool
		wantErr       string // "" = no error; else a word the reason must contain
	}{
		{"password, no e-mail", "a long password", "", false, false, ""},
		{"password, e-mail, mail on", "a long password", "a@b.c", true, false, ""},
		{"password, e-mail, mail off", "a long password", "a@b.c", false, false, ""},
		{"no password, e-mail, mail on", "", "a@b.c", true, true, ""},
		{"no password, e-mail, mail off", "", "a@b.c", false, false, "off"},
		{"no password, no e-mail, mail on", "", "", true, false, "no e-mail"},
		{"no password, blank e-mail, mail on", "", "  ", true, false, "no e-mail"},
		{"no password, no e-mail, mail off", "", "", false, false, "no e-mail"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			invite, err := NewUserCredential(tt.password, tt.email, tt.mailAvailable)
			if invite != tt.wantInvite {
				t.Fatalf("invite = %v, want %v", invite, tt.wantInvite)
			}
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) || ve.Field != "password" || !strings.Contains(ve.Reason, tt.wantErr) {
				t.Fatalf("err = %v, want a password error naming %q", err, tt.wantErr)
			}
		})
	}
}
