// Package importer CSVの行変換とファイルの分割、分類、再構成を行う。
package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
)

const (
	SalesRecord = "sales_record"
	LedgerEntry = "ledger_entry"
	BinaryAsset = "binary_asset"
)

const decimalScale = 2

// maxDecimalExponent 小数の文字列は指数の分だけ0を並べるため、数文字の入力でもプロセスのメモリを使い切る。
const maxDecimalExponent = 1000

// Attr 1列分の値。Textは冪等キーの計算に使う丸め前の表記で、ValueはDBに書く値。
type Attr struct {
	Name  string
	Text  *string
	Value any
}

// Record 検証を通った1行。
type Record struct{ Attrs []Attr }

// IdempotencyKey 行の冪等キー。
func (r Record) IdempotencyKey() string { return *r.Attrs[len(r.Attrs)-1].Text }

// RowError 行の内容に原因がある失敗。ほかの行の取り込みは続ける。
type RowError struct{ Messages []string }

func (e *RowError) Error() string { return strings.Join(e.Messages, ", ") }

func rowErrorf(format string, args ...any) error {
	return &RowError{[]string{fmt.Sprintf(format, args...)}}
}

// ExpectedHeaders 取り込み先ごとの見出し行。
func ExpectedHeaders(kind string) []string {
	switch kind {
	case SalesRecord:
		return []string{"recorded_on", "customer_code", "product_code", "quantity", "unit_price", "amount", "memo"}
	case LedgerEntry:
		return []string{"posted_on", "account_code", "debit", "credit", "description"}
	}
	return nil
}

// rowReader 最初の失敗を覚え、以降の読み取りを止める。
type rowReader struct {
	get   func(string) *string
	today time.Time
	attrs []Attr
	err   error
}

func (r *rowReader) add(name, text string, value any) {
	r.attrs = append(r.attrs, Attr{Name: name, Text: &text, Value: value})
}

func (r *rowReader) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

func inspect(v *string) string {
	if v == nil {
		return "nil"
	}
	return rubycompat.Inspect(*v)
}

// stripped 前後の空白を除いた値。nilは空文字列になる。
func (r *rowReader) stripped(name string) (raw *string, s string) {
	raw = r.get(name)
	if raw != nil {
		s = rubycompat.Strip(*raw)
	}
	return raw, s
}

func (r *rowReader) date(name string) {
	raw, s := r.stripped(name)
	if r.err != nil {
		return
	}
	if s == "" {
		r.fail(rowErrorf("%s is blank", name))
		return
	}
	d, err := rubycompat.ParseDate(s, r.today)
	if err != nil {
		r.fail(rowErrorf("%s has invalid format: %s", name, inspect(raw)))
		return
	}
	r.add(name, d.String(), d.String())
}

func (r *rowReader) required(name string, limit int) {
	_, s := r.stripped(name)
	switch {
	case s == "":
		r.fail(rowErrorf("%s is blank", name))
	case utf8.RuneCountInString(s) > limit:
		r.fail(rowErrorf("%s exceeds %d chars", name, limit))
	default:
		r.add(name, s, s)
	}
}

func (r *rowReader) optional(name string, limit int) {
	_, s := r.stripped(name)
	switch {
	case s == "":
		r.attrs = append(r.attrs, Attr{Name: name})
	case utf8.RuneCountInString(s) > limit:
		r.fail(rowErrorf("value exceeds %d chars", limit))
	default:
		r.add(name, s, s)
	}
}

func (r *rowReader) integer(name string) (negative bool) {
	raw, s := r.stripped(name)
	if s == "" {
		r.fail(rowErrorf("%s is blank", name))
		return false
	}
	n, err := rubycompat.ParseInteger(s)
	if err != nil {
		r.fail(rowErrorf("%s is not an integer: %s", name, inspect(raw)))
		return false
	}
	r.add(name, n.String(), n)
	return n.Sign() < 0
}

func (r *rowReader) decimal(name string, blankAsZero bool) rubycompat.Decimal {
	raw, s := r.stripped(name)
	if blankAsZero && (raw == nil || rubycompat.Blank(*raw)) {
		s = "0"
	}
	d, err := rubycompat.ParseDecimal(s)
	if err != nil {
		r.fail(rowErrorf("%s is not a decimal: %s", name, inspect(raw)))
		return d
	}
	if e := d.Exponent(); e > maxDecimalExponent || e < -maxDecimalExponent {
		r.fail(rowErrorf("%s is out of range: %s", name, inspect(raw)))
		return d
	}
	r.add(name, d.String(), d.Round(decimalScale))
	return d
}

func (r *rowReader) finish(label, base string) (Record, error) {
	if r.err != nil {
		return Record{}, r.err
	}
	parts := []string{base, label}
	for _, a := range r.attrs {
		text := ""
		if a.Text != nil {
			text = *a.Text
		}
		parts = append(parts, text)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	key := hex.EncodeToString(sum[:])
	r.add("idempotency_key", key, key)
	return Record{Attrs: r.attrs}, nil
}

// blankColumns Unicodeの空白だけの必須列を、モデルの検証と同じ文言で返す。
func (r *rowReader) blankColumns(labels map[string]string) error {
	var messages []string
	for _, a := range r.attrs {
		if label, ok := labels[a.Name]; ok && rubycompat.Blank(*a.Text) {
			messages = append(messages, label+" can't be blank")
		}
	}
	if messages == nil {
		return nil
	}
	return &RowError{messages}
}

// MapRow CSVの1行を取り込み先の列に変換し、検証する。
func MapRow(kind string, get func(string) *string, base string, today time.Time) (Record, error) {
	r := &rowReader{get: get, today: today}
	switch kind {
	case SalesRecord:
		return r.sales(base)
	case LedgerEntry:
		return r.ledger(base)
	}
	return Record{}, rowErrorf("unknown target_kind: %s", rubycompat.Inspect(kind))
}

func (r *rowReader) sales(base string) (Record, error) {
	r.date("recorded_on")
	r.required("customer_code", 32)
	r.required("product_code", 32)
	negative := r.integer("quantity")
	r.decimal("unit_price", false)
	r.decimal("amount", false)
	r.optional("memo", 255)
	if negative {
		r.fail(rowErrorf("quantity must be >= 0"))
	}
	if r.err == nil {
		r.err = r.blankColumns(map[string]string{"customer_code": "Customer code", "product_code": "Product code"})
	}
	return r.finish("sales", base)
}

func (r *rowReader) ledger(base string) (Record, error) {
	r.date("posted_on")
	r.required("account_code", 16)
	debit, credit := r.decimal("debit", true), r.decimal("credit", true)
	r.optional("description", 255)
	if !debit.Positive() && !credit.Positive() {
		r.fail(rowErrorf("debit or credit must be positive"))
	}
	if r.err == nil {
		r.err = r.ledgerModelErrors(debit, credit)
	}
	return r.finish("ledger", base)
}

func (r *rowReader) ledgerModelErrors(debit, credit rubycompat.Decimal) error {
	var messages []string
	if rowErr, ok := errors.AsType[*RowError](r.blankColumns(map[string]string{"account_code": "Account code"})); ok {
		messages = rowErr.Messages
	}
	// 検証は列の桁に丸めた後の値を見るため、0.001だけの行はここで落ちる。
	if !debit.Round(decimalScale).Positive() && !credit.Round(decimalScale).Positive() {
		messages = append(messages, "either debit or credit must be positive")
	}
	if messages == nil {
		return nil
	}
	return &RowError{messages}
}
