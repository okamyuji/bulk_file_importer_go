package rubycompat

import (
	"fmt"
	"math/big"
	"time"
)

// reformJD グレゴリオ暦への切り替え日（Date::ITALY）。
const reformJD = 2299161

// Date 年の桁数に上限のない日付。
type Date struct {
	Year       *big.Int
	Month, Day int
}

func (d Date) String() string {
	sign, year := "", d.Year
	if year.Sign() < 0 {
		sign, year = "-", new(big.Int).Neg(year)
	}
	return fmt.Sprintf("%s%04s-%02d-%02d", sign, year.String(), d.Month, d.Day)
}

// floorDiv bは正の数に限る。
func floorDiv(a, b int) int {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

func floorMod(a, b int) int { return a - b*floorDiv(a, b) }

func civilToJD(y, m, d int) int {
	if m <= 2 {
		y--
		m += 12
	}
	a := floorDiv(y, 100)
	b := 2 - a + floorDiv(a, 4)
	jd := floorDiv(1461*(y+4716), 4) + 306001*(m+1)/10000 + d + b - 1524
	if jd < reformJD {
		jd -= b
	}
	return jd
}

func jdToCivil(jd int) (y, m, d int) {
	a := jd
	if jd >= reformJD {
		x := floorDiv(4*jd-7468865, 146097)
		a = jd + 1 + x - floorDiv(x, 4)
	}
	b := a + 1524
	c := floorDiv(20*b-2442, 7305)
	k := floorDiv(1461*c, 4)
	e := (b - k) * 10000 / 306001
	d = b - k - 306001*e/10000
	if e <= 13 {
		return c - 4716, e - 1, d
	}
	return c - 4715, e - 13, d
}

func validCivil(y, m, d int) (int, bool) {
	if m < 1 || m > 12 || d < 1 || d > 31 {
		return 0, false
	}
	jd := civilToJD(y, m, d)
	ry, rm, rd := jdToCivil(jd)
	return jd, ry == y && rm == m && rd == d
}

func yearStart(y int) int { return civilToJD(y, 1, 1) }

func validOrdinal(y, d int) (int, bool) {
	jd := yearStart(y) + d - 1
	return jd, d >= 1 && jd < yearStart(y+1)
}

func commercialStart(y int) int {
	jd := civilToJD(y, 1, 4)
	return jd - floorMod(jd, 7)
}

func validCommercial(y, w, d int) (int, bool) {
	jd := commercialStart(y) + 7*(w-1) + d - 1
	return jd, w >= 1 && d >= 1 && d <= 7 && jd < commercialStart(y+1)
}

// validWeekNumber0 日曜始まりの週番号0における曜日dの日付。年の初日より前になる日は無効。
func validWeekNumber0(y, d int) (int, bool) {
	first := yearStart(y) + 6
	jd := first - floorMod(first+1, 7) - 7 + d
	return jd, jd >= yearStart(y)
}

func commercial(jd int) (y, w int) {
	y, _, _ = jdToCivil(jd + 3 - floorMod(jd, 7))
	return y, (jd-commercialStart(y))/7 + 1
}

// fragments 文字列から取り出した日付の要素。無い要素はキーを持たない。
type fragments map[string]*big.Int

func (f fragments) set(key string, v int) { f[key] = big.NewInt(int64(v)) }

func (f fragments) has(keys ...string) bool {
	for _, k := range keys {
		if f[k] == nil {
			return false
		}
	}
	return true
}

// int 年以外の要素を読む。Date.parseはCのintに収まらない値を受け付けない。
func (f fragments) int(key string) (int, error) {
	v := f[key]
	if !v.IsInt64() || v.Int64() != int64(int32(v.Int64())) {
		return 0, ErrSyntax
	}
	return int(v.Int64()), nil
}

var completions = []struct {
	name string
	keys []string
}{
	{"time", []string{"hour", "min", "sec"}},
	{"ordinal", []string{"year", "yday", "hour", "min", "sec"}},
	{"civil", []string{"year", "mon", "mday", "hour", "min", "sec"}},
	{"commercial", []string{"cwyear", "cweek", "cwday", "hour", "min", "sec"}},
	{"wday", []string{"wday", "hour", "min", "sec"}},
	{"wnum0", []string{"year", "wnum0", "wday", "hour", "min", "sec"}},
	{"", []string{"cwyear", "cweek", "wday", "hour", "min", "sec"}},
}

// closest 要素が最も多くそろっている形。completeは、欠けた要素がないかどうか。
func (f fragments) closest() (name string, keys []string, complete bool) {
	best := 0
	for _, c := range completions {
		n := 0
		for _, k := range c.keys {
			if f.has(k) {
				n++
			}
		}
		if n > best {
			best, name, keys = n, c.name, c.keys
		}
	}
	return name, keys, best == len(keys)
}

func (f fragments) complete(today time.Time) {
	name, keys, complete := f.closest()
	if complete {
		return
	}
	jd := civilToJD(today.Year(), int(today.Month()), today.Day())
	cy, cw := commercial(jd)
	now := map[string]int{"year": today.Year(), "mon": int(today.Month()), "cwyear": cy, "cweek": cw}
	fallback := func(defaults map[string]int) {
		for k, v := range defaults {
			if !f.has(k) {
				f.set(k, v)
			}
		}
	}
	fillLeading := func() {
		for _, k := range keys {
			if f.has(k) {
				return
			}
			if v, ok := now[k]; ok {
				f.set(k, v)
			}
		}
	}
	switch name {
	case "ordinal":
		fallback(map[string]int{"year": now["year"], "yday": 1})
	case "civil":
		fillLeading()
		fallback(map[string]int{"mon": 1, "mday": 1})
	case "commercial":
		fillLeading()
		fallback(map[string]int{"cweek": 1, "cwday": 1})
	case "wday":
		f.set("jd", jd-int(today.Weekday())+int(f["wday"].Int64()))
	case "wnum0":
		fallback(map[string]int{"year": now["year"], "wnum0": 0, "wday": 0})
	}
}

// bigCycle 曜日と閏年が一巡する年数。グレゴリオ暦の400年と、紀元前に使うユリウス暦の28年の公倍数。
var bigCycle = big.NewInt(2800)

// reduceYear 桁数の多い年を、同じ暦のままintで計算できる範囲に移す。
func reduceYear(y *big.Int) (int, *big.Int) {
	if y.IsInt64() && y.Int64()/10000 == 0 {
		return int(y.Int64()), new(big.Int)
	}
	base := int64(2000)
	if y.Sign() == -1 {
		base = -2800
	}
	small := new(big.Int).Mod(y, bigCycle).Int64() + base
	return int(small), new(big.Int).Sub(y, big.NewInt(small))
}

func dateFromJD(jd int, shift *big.Int) Date {
	y, m, d := jdToCivil(jd)
	return Date{Year: new(big.Int).Add(big.NewInt(int64(y)), shift), Month: m, Day: d}
}

// resolve rt__valid_date_frags_p と同じ順に、そろった要素の組を試す。
func (f fragments) resolve() (Date, error) {
	if f.has("jd") {
		return dateFromJD(int(f["jd"].Int64()), new(big.Int)), nil
	}
	weekday := "cwday"
	if !f.has("cwday") {
		weekday = "wday"
		if f.has("wday") && f["wday"].Sign() == 0 && !f.has("wnum0") {
			f.set("wday", 7)
		}
	}
	for _, try := range []struct {
		keys  []string
		valid func(y int, v []int) (int, bool)
	}{
		{[]string{"year", "yday"}, func(y int, v []int) (int, bool) { return validOrdinal(y, v[0]) }},
		{[]string{"year", "mon", "mday"}, func(y int, v []int) (int, bool) { return validCivil(y, v[0], v[1]) }},
		{[]string{"cwyear", "cweek", weekday}, func(y int, v []int) (int, bool) { return validCommercial(y, v[0], v[1]) }},
		{[]string{"year", "wnum0", "wday"}, func(y int, v []int) (int, bool) { return validWeekNumber0(y, v[1]) }},
	} {
		if !f.has(try.keys...) {
			continue
		}
		var values []int
		for _, k := range try.keys[1:] {
			v, err := f.int(k)
			if err != nil {
				return Date{}, err
			}
			values = append(values, v)
		}
		y, shift := reduceYear(f[try.keys[0]])
		if jd, ok := try.valid(y, values); ok {
			return dateFromJD(jd, shift), nil
		}
	}
	return Date{}, ErrSyntax
}

// ParseDate Date.parse(s) と同じ規則で読む。欠けた要素はtodayで補う。
func ParseDate(s string, today time.Time) (Date, error) {
	const limit = 128
	if len(s) > limit {
		return Date{}, ErrSyntax
	}
	f, err := scanDate(s)
	if err != nil {
		return Date{}, err
	}
	if f.has("yday") || !f.has("year", "mon", "mday") {
		f.complete(today)
	}
	return f.resolve()
}
