package rubycompat

import (
	"errors"
	"testing"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/golden"
)

type result struct {
	OK    *string `json:"ok"`
	Error *string `json:"error"`
}

func TestInspectMatchesRuby(t *testing.T) {
	for _, c := range golden.Load[struct {
		In string `json:"in"`
		OK string `json:"ok"`
	}](t, "inspect") {
		if got := Inspect(c.In); got != c.OK {
			t.Errorf("Inspect(%q) = %s, want %s", c.In, got, c.OK)
		}
	}
}

func TestParseDateMatchesRuby(t *testing.T) {
	type example struct {
		result
		In    string `json:"in"`
		Today string `json:"today"`
	}
	for _, c := range append(golden.Load[example](t, "dates"), golden.Load[example](t, "dates_today")...) {
		if Strip(c.In) == "" {
			continue
		}
		today, err := time.Parse(time.DateOnly, c.Today)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseDate(Strip(c.In), today)
		switch {
		case c.OK == nil && err == nil:
			t.Errorf("ParseDate(%q) = %s, want error", c.In, got)
		case c.OK != nil && err != nil:
			t.Errorf("ParseDate(%q) error %v, want %s", c.In, err, *c.OK)
		case c.OK != nil && got.String() != *c.OK:
			t.Errorf("ParseDate(%q) = %s, want %s", c.In, got, *c.OK)
		}
	}
}

func TestParseNumbersMatchRuby(t *testing.T) {
	for _, c := range golden.Load[struct {
		In  string `json:"in"`
		Int result `json:"int"`
		Dec result `json:"dec"`
	}](t, "numbers") {
		if Strip(c.In) != "" {
			i, err := ParseInteger(Strip(c.In))
			if (err == nil) != (c.Int.OK != nil) {
				t.Errorf("ParseInteger(%q) err = %v, want %v", c.In, err, c.Int)
			} else if err == nil && i.String() != *c.Int.OK {
				t.Errorf("ParseInteger(%q) = %s, want %s", c.In, i, *c.Int.OK)
			}
		}
		d, err := ParseDecimal(Strip(c.In))
		if (err == nil) != (c.Dec.OK != nil) {
			t.Errorf("ParseDecimal(%q) err = %v, want ok=%v", c.In, err, c.Dec.OK != nil)
		} else if err == nil && d.String() != *c.Dec.OK {
			t.Errorf("ParseDecimal(%q) = %s, want %s", c.In, d, *c.Dec.OK)
		}
	}
}

func TestExtnameMatchesRuby(t *testing.T) {
	for in, want := range map[string]string{"a.csv": ".csv", ".csv": "", "..csv": "", "x.tar.gz": ".gz", "x.": ".", "d.x/y": "", "d/x.CSV": ".CSV", "x.csv ": ".csv ", "": "", "x.csv/": ".csv"} {
		if got := Extname(in); got != want {
			t.Errorf("Extname(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDecimalRoundsHalfAwayFromZero(t *testing.T) {
	for in, want := range map[string]string{"1.005": "1.01", "1.004": "1.0", "-2.675": "-2.68", "0.005": "0.01", "0.0049": "0.0", "-0.001": "-0.0", "9.999": "10.0", "99.995": "100.0", "0.05": "0.05", "12": "12.0", "1e20": "100000000000000000000.0", "NaN": "NaN", "-Infinity": "-Infinity"} {
		d, err := ParseDecimal(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Round(2).String(); got != want {
			t.Errorf("Round(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestDecimalPositive(t *testing.T) {
	for in, want := range map[string]bool{"1": true, "0.001": true, "Infinity": true, "0": false, "-0": false, "-1": false, "-Infinity": false, "NaN": false} {
		d, err := ParseDecimal(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Positive(); got != want {
			t.Errorf("Positive(%s) = %v, want %v", in, got, want)
		}
	}
}

func TestDecimalExponentMatchesBigDecimal(t *testing.T) {
	for in, want := range map[string]int{"1e999": 1000, "1e-1000": -999, "120.50": 3, "0.05": -1, "0": 0, "Infinity": 0, "NaN": 0} {
		d, err := ParseDecimal(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Exponent(); got != want {
			t.Errorf("Exponent(%s) = %d, want %d", in, got, want)
		}
	}
}

func TestBlank(t *testing.T) {
	for in, want := range map[string]bool{"": true, " \t\n": true, "\u3000\u0085": true, "a": false, " a ": false, "\u200b": false} {
		if got := Blank(in); got != want {
			t.Errorf("Blank(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestErrorKeepsRubyClassAndMessage(t *testing.T) {
	err, ok := errors.AsType[*Error](ArgumentErrorf("bad %d", 1))
	if !ok || err.Class != "ArgumentError" || err.Error() != "bad 1" {
		t.Errorf("ArgumentErrorf = %+v", err)
	}
}
