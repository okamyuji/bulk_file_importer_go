package importer

import (
	"bytes"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/golden"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
)

func TestMapRowMatchesRuby(t *testing.T) {
	today := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	for i, c := range golden.Load[struct {
		Kind   string             `json:"kind"`
		Row    map[string]*string `json:"row"`
		Attrs  map[string]*string `json:"attrs"`
		Errors []string           `json:"errors"`
	}](t, "rows") {
		rec, err := MapRow(c.Kind, func(name string) *string { return c.Row[name] }, "base", today)
		if c.Errors != nil {
			rowErr, ok := errors.AsType[*RowError](err)
			if !ok {
				t.Errorf("case %d: err = %v, want %q", i, err, c.Errors)
			} else if got, want := strconv.Quote(joined(rowErr.Messages)), strconv.Quote(joined(c.Errors)); got != want {
				t.Errorf("case %d: errors = %s, want %s", i, got, want)
			}
			continue
		}
		if err != nil {
			t.Errorf("case %d: unexpected error %v", i, err)
			continue
		}
		c.Attrs["idempotency_key"] = c.Attrs["digest"]
		delete(c.Attrs, "digest")
		if len(rec.Attrs) != len(c.Attrs) {
			t.Errorf("case %d: %d attrs, want %d", i, len(rec.Attrs), len(c.Attrs))
		}
		if got, want := rec.IdempotencyKey(), *c.Attrs["idempotency_key"]; got != want {
			t.Errorf("case %d: key = %s, want %s", i, got, want)
		}
		for _, a := range rec.Attrs {
			want := c.Attrs[a.Name]
			if (a.Text == nil) != (want == nil) || want != nil && *a.Text != *want {
				t.Errorf("case %d: %s differs from %v", i, a.Name, want)
			}
		}
	}
}

func joined(ss []string) string {
	var b bytes.Buffer
	for _, s := range ss {
		b.WriteString(s + "\n")
	}
	return b.String()
}

func TestMapRowRejectsUnknownTarget(t *testing.T) {
	_, err := MapRow("zzz", func(string) *string { return nil }, "base", time.Now())
	if err == nil || err.Error() != `unknown target_kind: "zzz"` {
		t.Errorf("err = %v", err)
	}
}

func TestMapRowReportsUnrepresentableDateAsRowError(t *testing.T) {
	row := map[string]string{"posted_on": "99999999999-1-99999999999", "account_code": "A", "debit": "1"}
	_, err := MapRow("ledger_entry", func(n string) *string { v := row[n]; return &v }, "base", time.Now())
	if _, isRow := errors.AsType[*RowError](err); !isRow || err.Error() != `posted_on has invalid format: "99999999999-1-99999999999"` {
		t.Errorf("err = %v", err)
	}
}

func TestRecordValuesAreRoundedToTheColumnScale(t *testing.T) {
	row := map[string]string{"recorded_on": "2026-01-01", "customer_code": "C", "product_code": "P", "quantity": "1", "unit_price": "1.005", "amount": "-2.675"}
	rec, err := MapRow("sales_record", func(n string) *string {
		if v, ok := row[n]; ok {
			return &v
		}
		return nil
	}, "base", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, a := range rec.Attrs {
		got[a.Name] = a.Value
		if d, ok := a.Value.(rubycompat.Decimal); ok {
			got[a.Name] = d.String()
		}
	}
	if got["unit_price"] != "1.01" || got["amount"] != "-2.68" || got["memo"] != nil {
		t.Errorf("values = %v", got)
	}
}

func TestClassifyMatchesRuby(t *testing.T) {
	for _, c := range golden.Load[struct {
		Body      []byte    `json:"body"`
		Name      string    `json:"name"`
		Target    string    `json:"target"`
		Requested *string   `json:"requested"`
		OK        [2]string `json:"ok"`
		Error     string    `json:"error"`
	}](t, "classify") {
		slices.Reverse(c.Body)
		requested := ""
		if c.Requested != nil {
			requested = *c.Requested
		}
		got, err := Classify(bytes.NewReader(c.Body), c.Name, c.Target, requested)
		if c.Error != "" {
			if unsupported, ok := errors.AsType[*UnsupportedFileError](err); !ok || unsupported.Error() != c.Error {
				t.Errorf("Classify(%.30q, %q, %s, %q) err = %v, want %s", c.Body, c.Name, c.Target, requested, err, c.Error)
			}
			continue
		}
		if err != nil || got.InputKind != c.OK[0] || got.ContentType != c.OK[1] {
			t.Errorf("Classify(%.30q, %q, %s, %q) = %v, %v, want %v", c.Body, c.Name, c.Target, requested, got, err, c.OK)
		}
	}
}

func TestMapRowLimitsDecimalExponent(t *testing.T) {
	row := map[string]string{"recorded_on": "2026-04-01", "customer_code": "C", "product_code": "P", "quantity": "1", "amount": "1"}
	for price, want := range map[string]string{
		"1e999": "", "1e-1001": "",
		"1e1000":               `unit_price is out of range: "1e1000"`,
		"1e-1002":              `unit_price is out of range: "1e-1002"`,
		"1e1000000000":         `unit_price is out of range: "1e1000000000"`,
		"1e100000000000000000": `unit_price is out of range: "1e100000000000000000"`,
	} {
		_, err := MapRow("sales_record", func(name string) *string {
			v := row[name]
			if name == "unit_price" {
				v = price
			}
			return &v
		}, "base", time.Now())
		got := ""
		if rowErr, ok := errors.AsType[*RowError](err); ok {
			got = joined(rowErr.Messages)
		}
		if strings.TrimSpace(got) != want {
			t.Errorf("%s: %q, want %q", price, got, want)
		}
	}
}
