package web

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
)

const (
	maxEmailChars    = 255
	maxNameChars     = 50
	minPasswordChars = 6
	maxPasswordChars = 128
)

var emailPattern = regexp.MustCompile(`\A[^@\s\v]+@[^@\s\v]+\z`)

type fieldError struct{ attribute, message string }

type fieldErrors []fieldError

func (e fieldErrors) messages() []string {
	list := []string{}
	for _, f := range e {
		label := strings.ReplaceAll(f.attribute, "_", " ")
		list = append(list, strings.ToUpper(label[:1])+label[1:]+" "+f.message)
	}
	return list
}

func (e fieldErrors) attributes() []string {
	list := []string{}
	for _, f := range e {
		if !slices.Contains(list, f.attribute) {
			list = append(list, f.attribute)
		}
	}
	return list
}

// userForm 登録の入力。型が違えば確認用パスワードは一致しないため、元の値も残す。
type userForm struct {
	email, password, name        string
	rawPassword, rawConfirmation any
}

// scalarText 数値と真偽値を、to_sと同じ文字列にする。
func scalarText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case bool:
		return fmt.Sprint(v)
	case json.Number:
		if !strings.ContainsAny(v.String(), ".eE") {
			return v.String()
		}
		if f, err := v.Float64(); err == nil {
			return string(railsfmt.JSON(railsfmt.Float(f)))
		}
	}
	return ""
}

// columnText 文字列の列に入るときの値。真偽値は1と0になる。
func columnText(v any) string {
	if b, ok := v.(bool); ok {
		if b {
			return "1"
		}
		return "0"
	}
	return scalarText(v)
}

func newUserForm(p map[string]any) userForm {
	return userForm{
		email:           normalizeEmail(columnText(p["email"])),
		name:            columnText(p["name"]),
		password:        scalarText(p["password"]),
		rawPassword:     p["password"],
		rawConfirmation: p["password_confirmation"],
	}
}

func normalizeEmail(s string) string { return rubycompat.Strip(strings.ToLower(s)) }

func (u userForm) validate(taken func(email string) bool) fieldErrors {
	var errs fieldErrors
	add := func(attribute, format string, args ...any) {
		errs = append(errs, fieldError{attribute, fmt.Sprintf(format, args...)})
	}
	if rubycompat.Blank(u.email) {
		add("email", "can't be blank")
	} else {
		if taken(u.email) {
			add("email", "has already been taken")
		}
		if !emailPattern.MatchString(u.email) {
			add("email", "is invalid")
		}
	}
	blank := u.rawPassword == nil || u.rawPassword == false || rubycompat.Blank(u.password)
	if blank {
		add("password", "can't be blank")
	}
	if u.rawConfirmation != nil && u.rawConfirmation != u.rawPassword {
		add("password_confirmation", "doesn't match Password")
	}
	if !blank {
		errs = append(errs, passwordErrors(u.password)...)
	}
	if utf8.RuneCountInString(u.email) > maxEmailChars {
		add("email", "is too long (maximum is %d characters)", maxEmailChars)
	}
	if rubycompat.Blank(u.name) {
		add("name", "can't be blank")
	}
	if utf8.RuneCountInString(u.name) > maxNameChars {
		add("name", "is too long (maximum is %d characters)", maxNameChars)
	}
	return errs
}

func passwordErrors(password string) fieldErrors {
	var errs fieldErrors
	switch n := utf8.RuneCountInString(password); {
	case n < minPasswordChars:
		errs = append(errs, fieldError{"password", fmt.Sprintf("is too short (minimum is %d characters)", minPasswordChars)})
	case n > maxPasswordChars:
		errs = append(errs, fieldError{"password", fmt.Sprintf("is too long (maximum is %d characters)", maxPasswordChars)})
	}
	if strings.Contains(password, "\x00") {
		errs = append(errs, fieldError{"password", "is invalid"})
	}
	return errs
}
