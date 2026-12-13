package rubycompat

import (
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// ErrSyntax RubyのArgumentErrorに当たる、値として読めない入力。
var ErrSyntax = errors.New("invalid value")

var (
	integerPattern = regexp.MustCompile(`^([-+]?)(?:0[dD])?([0-9]+(?:_[0-9]+)*)$`)
	wholePattern   = regexp.MustCompile(`^[-+]?[0-9]+(?:_[0-9]+)*$`)
)

// ParseInteger Integer(s, 10) と同じ規則で読む。
func ParseInteger(s string) (*big.Int, error) {
	m := integerPattern.FindStringSubmatch(s)
	if m == nil {
		return nil, ErrSyntax
	}
	n, _ := new(big.Int).SetString(strings.ReplaceAll(m[2], "_", ""), 10)
	if m[1] == "-" {
		n.Neg(n)
	}
	return n, nil
}

type decimalKind int

const (
	finite decimalKind = iota
	infinite
	nan
)

// Decimal BigDecimalの値。有限の値は 0.digits × 10^exp を表す。
type Decimal struct {
	kind   decimalKind
	neg    bool
	digits string
	exp    int
}

var decimalPattern = regexp.MustCompile(`^([-+]?)([0-9]+(?:_[0-9]+)*)?(?:(\.)([0-9]+(?:_[0-9]+)*)?)?(?:[eEdD]([-+]?[0-9]+(?:_[0-9]+)*))?$`)

// ParseDecimal BigDecimal(s) と同じ規則で読む。
func ParseDecimal(s string) (Decimal, error) {
	switch s {
	case "NaN":
		return Decimal{kind: nan}, nil
	case "Infinity", "+Infinity":
		return Decimal{kind: infinite}, nil
	case "-Infinity":
		return Decimal{kind: infinite, neg: true}, nil
	}
	// BigDecimalは整数だけの表記に限り、末尾の_を1つ読み飛ばす。
	if t, ok := strings.CutSuffix(s, "_"); ok && wholePattern.MatchString(t) {
		s = t
	}
	m := decimalPattern.FindStringSubmatch(s)
	if m == nil || m[2] == "" && m[4] == "" {
		return Decimal{}, ErrSyntax
	}
	whole, frac := strings.ReplaceAll(m[2], "_", ""), strings.ReplaceAll(m[4], "_", "")
	all := whole + frac
	digits := strings.TrimLeft(all, "0")
	d := Decimal{neg: m[1] == "-", digits: strings.TrimRight(digits, "0")}
	if d.digits == "" {
		return d, nil
	}
	exp := 0
	if m[5] != "" {
		var err error
		if exp, err = strconv.Atoi(strings.ReplaceAll(m[5], "_", "")); err != nil {
			if strings.HasPrefix(m[5], "-") {
				return Decimal{neg: d.neg}, nil
			}
			return Decimal{kind: infinite, neg: d.neg}, nil
		}
	}
	d.exp = len(whole) - (len(all) - len(digits)) + exp
	return d, nil
}

// String BigDecimal#to_s("F") と同じ表記を返す。
func (d Decimal) String() string {
	sign := ""
	if d.neg {
		sign = "-"
	}
	switch {
	case d.kind == nan:
		return "NaN"
	case d.kind == infinite:
		return sign + "Infinity"
	case d.digits == "":
		return sign + "0.0"
	case d.exp <= 0:
		return sign + "0." + strings.Repeat("0", -d.exp) + d.digits
	case d.exp >= len(d.digits):
		return sign + d.digits + strings.Repeat("0", d.exp-len(d.digits)) + ".0"
	}
	return sign + d.digits[:d.exp] + "." + d.digits[d.exp:]
}

// Exponent BigDecimal#exponent と同じ。0、無限大、NaNでは0を返す。
func (d Decimal) Exponent() int { return d.exp }

// Positive BigDecimal#positive? と同じ。
func (d Decimal) Positive() bool {
	return d.kind != nan && !d.neg && (d.kind == infinite || d.digits != "")
}

// Round 小数点以下places桁に、0から遠い側へ四捨五入する。
func (d Decimal) Round(places int) Decimal {
	keep := d.exp + places
	if d.kind != finite || keep >= len(d.digits) {
		return d
	}
	if keep < 0 {
		return Decimal{neg: d.neg}
	}
	n, _ := new(big.Int).SetString("0"+d.digits[:keep], 10)
	if d.digits[keep] >= '5' {
		n.Add(n, big.NewInt(1))
	}
	digits := n.String()
	if digits == "0" {
		return Decimal{neg: d.neg}
	}
	return Decimal{neg: d.neg, digits: strings.TrimRight(digits, "0"), exp: len(digits) - places}
}
