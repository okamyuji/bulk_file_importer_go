package web

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/okamyuji/bulk_file_importer_go/internal/golden"
)

func TestValidateUserMatchesRuby(t *testing.T) {
	type sample struct {
		Email        any      `json:"email"`
		Password     any      `json:"password"`
		Confirmation any      `json:"confirmation"`
		Name         any      `json:"name"`
		Messages     []string `json:"messages"`
		Attributes   []string `json:"attributes"`
		StoredEmail  *string  `json:"stored_email"`
	}
	for _, s := range golden.Load[sample](t, "users") {
		u := newUserForm(map[string]any{"email": s.Email, "password": s.Password, "password_confirmation": s.Confirmation, "name": s.Name})
		errs := u.validate(func(string) bool { return false })
		if !slices.Equal(errs.messages(), s.Messages) || !slices.Equal(errs.attributes(), s.Attributes) {
			t.Errorf("%q %q %q %q:\n got %q %q\nwant %q %q", s.Email, s.Password, s.Confirmation, s.Name, errs.messages(), errs.attributes(), s.Messages, s.Attributes)
		}
		if s.StoredEmail != nil && u.email != *s.StoredEmail {
			t.Errorf("email %q stored as %q, want %q", s.Email, u.email, *s.StoredEmail)
		}
	}
}

func TestUserFormConvertsScalars(t *testing.T) {
	u := newUserForm(map[string]any{"email": "a@b", "password": json.Number("12345678"), "name": json.Number("42")})
	if u.name != "42" || u.password != "12345678" {
		t.Errorf("name %q, password %q", u.name, u.password)
	}
	if u := newUserForm(map[string]any{"name": true}); u.name != "1" {
		t.Errorf("true is stored as %q", u.name)
	}
	if errs := newUserForm(map[string]any{"email": "a@b", "name": "n", "password": json.Number("123456"), "password_confirmation": "123456"}).validate(func(string) bool { return true }); !slices.Equal(errs.messages(), []string{"Email has already been taken", "Password confirmation doesn't match Password"}) {
		t.Errorf("messages = %q", errs.messages())
	}
}

func TestOutdatedBrowserMatchesRuby(t *testing.T) {
	type sample struct {
		UserAgent string `json:"user_agent"`
		Blocked   bool   `json:"blocked"`
	}
	for _, s := range golden.Load[sample](t, "browsers") {
		if got := outdatedBrowser(s.UserAgent); got != s.Blocked {
			t.Errorf("outdatedBrowser(%q) = %v", s.UserAgent, got)
		}
	}
}

func TestPresentFollowsRubyPresence(t *testing.T) {
	for _, tt := range []struct {
		value any
		want  bool
	}{
		{nil, false}, {false, false}, {true, true}, {"", false}, {" 　\t", false}, {"\x00", true}, {"a", true},
		{json.Number("0"), true}, {[]any{}, false}, {[]any{"a"}, true}, {map[string]any{}, false}, {map[string]any{"a": "b"}, true},
	} {
		if got := present(tt.value); got != tt.want {
			t.Errorf("present(%#v) = %v, want %v", tt.value, got, tt.want)
		}
	}
}
