package rubycompat

import (
	"math/big"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	abbrDays   = "sun|mon|tue|wed|thu|fri|sat"
	abbrMonths = "jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec"
	era        = `c(?:e|\.e\.)|b(?:ce|\.c\.e\.)|a(?:d|\.d\.)|b(?:c|\.c\.)`
	// Goの正規表現には後読みが無い。数字の並びの先頭は、直前の1文字を読み捨てて表す。
	notDigit = `(?:^|[^0-9])`
)

// number 前置記号を伴うか、数字の並びの先頭から始まる数。グループを2つ使う。
func number(prefix string) string { return `(?:((?:` + prefix + `)\d+)|` + notDigit + `(\d+))` }

func fold(p string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + p) }

var (
	dayPattern    = fold(`\b(` + abbrDays + `)[^-/\d\s]*`)
	timePattern   = fold(notDigit + `(\d+\s*(?:(?::\s*\d+(?:\s*:\s*\d+(?:[,.]\d*)?)?|h(?:\s*\d+m?(?:\s*\d+s?)?)?)(?:\s*[ap](?:m\b|\.m\.))?|[ap](?:m\b|\.m\.)))(?:\s*((?:gmt|utc?)?[-+]\d+(?:[,.:]\d+(?::\d+)?)?|[[:alpha:]_.\s]+(?:standard|daylight)\stime\b|[[:alpha:]_]+(?:\sdst)?\b))?`)
	clockPattern  = fold(`^(\d+)h?(?:\s*:?\s*(\d+)m?(?:\s*:?\s*(\d+)(?:[,.](\d+))?s?)?)?(?:\s*([ap])(?:m\b|\.m\.))?`)
	euPattern     = fold(number(`'`) + `[^-\d\s]*\s*(` + abbrMonths + `)[^-\d\s']*(?:\s*(?:\b(` + era + `))?\s*('?-?\d+(?:(?:st|nd|rd|th)\b)?))?`)
	usPattern     = fold(`\b(` + abbrMonths + `)[^-\d\s']*\s*('?\d+)[^-\d\s']*(?:\s*,?\s*(` + era + `)?\s*('?-?\d+))?`)
	isoPattern    = regexp.MustCompile(number(`'[-+]?|[-+]`) + `-(\d+)-('?-?\d+)`)
	jisPattern    = fold(`\b([mtshr])(\d+)\.(\d+)\.(\d+)`)
	vms11Pattern  = fold(number(`'-?|-`) + `-(` + abbrMonths + `)[^-/.]*-('?-?\d+)`)
	vms12Pattern  = fold(`\b(` + abbrMonths + `)[^-/.]*-('?-?\d+)(?:-('?-?\d+))?`)
	slashPattern  = fold(number(`'-?|-`) + `/\s*('?\d+)(?:\D\s*('?-?\d+))?`)
	dotPattern    = fold(number(`'-?|-`) + `\.\s*('?\d+)\.\s*('?-?\d+)`)
	weekPattern   = fold(`\b(\d{2}|\d{4})?-?w(\d{2})(?:-?(\d))?\b`)
	weekDay       = fold(`-w-(\d)\b`)
	monthDayDash  = regexp.MustCompile(`--(\d{2})?-(\d{2})\b`)
	monthDay      = regexp.MustCompile(`--(\d{2})(\d{2})?\b`)
	notOrdinal    = regexp.MustCompile(`[,.](\d{2}|\d{4})-\d{3}\b`)
	ordinalDate   = regexp.MustCompile(`\b(\d{2}|\d{4})-(\d{3})\b`)
	notYearDay    = regexp.MustCompile(`\d-\d{3}\b`)
	yearDay       = regexp.MustCompile(`\b-(\d{3})\b`)
	yearPattern   = regexp.MustCompile(`'(\d+)\b`)
	monthPattern  = fold(`\b(` + abbrMonths + `)\S*`)
	mdayPattern   = fold(notDigit + `(\d+)(st|nd|rd|th)\b`)
	digitsPattern = fold(`(?:([-+])|` + notDigit + `)(\d{2,14})(?:\s*t?\s*(\d{2,6})?(?:[,.](\d*))?)?(?:\s*(z\b|[-+]\d{1,4}\b|\[[-+]?\d[^\]]*\]))?`)
	bcPattern     = fold(`\b(bc\b|bce\b|b\.c\.|b\.c\.e\.)`)
	restPattern   = regexp.MustCompile(`^\s*(\d{1,2})\s*$`)
)

// group 正規表現の1グループ。Rubyのnilと空文字列を区別する。
type group struct {
	text string
	ok   bool
}

func (g group) number() *big.Int {
	n, ok := new(big.Int).SetString(g.text, 10)
	if !ok {
		return new(big.Int)
	}
	return n
}

type scanner struct {
	text string
	frag fragments
	bc   bool
	// century 2桁の年に世紀を補うか。
	century bool
}

// take 一致した範囲を空白1つに置き換え、グループを返す。
func (s *scanner) take(p *regexp.Regexp) ([]group, bool) {
	loc := p.FindStringSubmatchIndex(s.text)
	if loc == nil {
		return nil, false
	}
	groups := make([]group, len(loc)/2)
	start := loc[0]
	for i := range groups {
		if loc[2*i] >= 0 {
			groups[i] = group{s.text[loc[2*i]:loc[2*i+1]], true}
		}
	}
	if readsAhead[p] {
		for _, at := range loc[2:] {
			if at >= 0 {
				start = at
				break
			}
		}
	}
	s.text = s.text[:start] + " " + s.text[loc[1]:]
	return groups, true
}

// readsAhead notDigitで直前の1文字を読み捨てる正規表現。置き換えの範囲からその1文字を外す。
var readsAhead = map[*regexp.Regexp]bool{
	timePattern: true, euPattern: true, isoPattern: true, vms11Pattern: true, slashPattern: true, dotPattern: true, mdayPattern: true, digitsPattern: true,
}

func either(a, b group) group {
	if a.ok {
		return a
	}
	return b
}

func month(g group) group {
	i := strings.Index(abbrMonths, strings.ToLower(g.text[:3]))
	return group{big.NewInt(int64(i/4 + 1)).String(), true}
}

func (s *scanner) contains(classes string) bool {
	for _, c := range classes {
		var ok bool
		switch c {
		case 'a':
			ok = strings.ContainsFunc(s.text, unicode.IsLetter)
		case '0':
			ok = strings.ContainsAny(s.text, "0123456789")
		default:
			ok = strings.ContainsRune(s.text, c)
		}
		if !ok {
			return false
		}
	}
	return true
}

func normalizeDateText(s string) string {
	var b strings.Builder
	gap := false
	for _, r := range s {
		word := unicode.IsLetter(r) || unicode.In(r, unicode.Nd, unicode.Nl, unicode.Other_Alphabetic)
		if !word && !strings.ContainsRune("-+',./:@[]", r) {
			gap = true
			continue
		}
		if gap {
			b.WriteByte(' ')
			gap = false
		}
		if utf8.RuneLen(r) > 1 {
			// Rubyの\bは非ASCIIの文字も単語とみなす。Goの\bはASCIIだけなので、単語文字の_に置き換える。
			r = '_'
		}
		b.WriteRune(r)
	}
	if gap {
		b.WriteByte(' ')
	}
	return b.String()
}

func scanDate(str string) (fragments, error) {
	s := &scanner{text: normalizeDateText(str), frag: fragments{}, century: true}
	if s.contains("a") {
		if g, ok := s.take(dayPattern); ok {
			s.frag.set("wday", strings.Index(abbrDays, strings.ToLower(g[1].text))/4)
		}
	}
	if s.contains("0") {
		if err := s.time(); err != nil {
			return nil, err
		}
	}
	for _, step := range []struct {
		classes string
		parse   func() bool
	}{
		{"a0", s.european}, {"a0", s.american}, {"0-", s.iso}, {"0.", s.japanese}, {"a0-", s.vms}, {"0/", s.slash}, {"0.", s.dot},
		{"0", s.isoWeekAndOrdinal}, {"0", s.year}, {"a", s.month}, {"0", s.monthDay}, {"0", s.digits},
	} {
		if s.contains(step.classes) && step.parse() {
			break
		}
	}
	if s.contains("a") {
		if _, ok := s.take(bcPattern); ok {
			s.bc = true
		}
	}
	if s.contains("0") {
		s.rest()
	}
	s.adjustYears()
	return s.frag, nil
}

func (s *scanner) adjustYears() {
	for _, k := range []string{"cwyear", "year"} {
		y := s.frag[k]
		if y == nil {
			continue
		}
		if s.bc {
			y = new(big.Int).Sub(big.NewInt(1), y)
		}
		if s.century && y.IsInt64() && y.Int64() >= 0 && y.Int64() <= 99 {
			base := int64(2000)
			if y.Int64() >= 69 {
				base = 1900
			}
			y = big.NewInt(y.Int64() + base)
		}
		s.frag[k] = y
	}
}

func (s *scanner) time() error {
	g, ok := s.take(timePattern)
	if !ok {
		return nil
	}
	c := clockPattern.FindStringSubmatch(g[1].text)
	if c == nil {
		return nil
	}
	for i, k := range []string{"hour", "min", "sec"} {
		if c[i+1] != "" {
			s.frag[k] = group{c[i+1], true}.number()
		}
	}
	if c[5] != "" {
		// Rubyは12時間制の時だけCのintに変換し、収まらなければ例外を出す。
		if _, err := s.frag.int("hour"); err != nil {
			return err
		}
	}
	return nil
}

func (s *scanner) european() bool {
	g, ok := s.take(euPattern)
	if !ok {
		return false
	}
	s.assign(g[5], month(g[3]), either(g[1], g[2]), isBC(g[4]))
	return true
}

func (s *scanner) american() bool {
	g, ok := s.take(usPattern)
	if !ok {
		return false
	}
	s.assign(g[4], month(g[1]), g[2], isBC(g[3]))
	return true
}

func isBC(g group) bool { return strings.HasPrefix(strings.ToLower(g.text), "b") }

func (s *scanner) numeric(p *regexp.Regexp) bool {
	g, ok := s.take(p)
	if !ok {
		return false
	}
	s.assign(either(g[1], g[2]), g[3], g[4], false)
	return true
}

func (s *scanner) iso() bool   { return s.numeric(isoPattern) }
func (s *scanner) slash() bool { return s.numeric(slashPattern) }
func (s *scanner) dot() bool   { return s.numeric(dotPattern) }

func (s *scanner) japanese() bool {
	g, ok := s.take(jisPattern)
	if !ok {
		return false
	}
	base := map[string]int64{"m": 1867, "t": 1911, "s": 1925, "h": 1988, "r": 2018}[strings.ToLower(g[1].text)]
	s.frag["year"] = new(big.Int).Add(g[2].number(), big.NewInt(base))
	s.frag["mon"], s.frag["mday"] = g[3].number(), g[4].number()
	return true
}

func (s *scanner) vms() bool {
	if g, ok := s.take(vms11Pattern); ok {
		s.assign(g[4], month(g[3]), either(g[1], g[2]), false)
		return true
	}
	if g, ok := s.take(vms12Pattern); ok {
		s.assign(g[3], month(g[1]), g[2], false)
		return true
	}
	return false
}

func (s *scanner) store(g []group, keys ...string) {
	for i, k := range keys {
		if g[i+1].ok {
			s.frag[k] = g[i+1].number()
		}
	}
}

func (s *scanner) isoWeekAndOrdinal() bool {
	for _, step := range []struct {
		pattern, unless *regexp.Regexp
		keys            []string
	}{
		{weekPattern, nil, []string{"cwyear", "cweek", "cwday"}},
		{weekDay, nil, []string{"cwday"}},
		{monthDayDash, nil, []string{"mon", "mday"}},
		{monthDay, nil, []string{"mon", "mday"}},
		{ordinalDate, notOrdinal, []string{"year", "yday"}},
		{yearDay, notYearDay, []string{"yday"}},
	} {
		if step.unless != nil && step.unless.MatchString(s.text) {
			continue
		}
		if g, ok := s.take(step.pattern); ok {
			s.store(g, step.keys...)
			return true
		}
	}
	return false
}

func (s *scanner) year() bool {
	g, ok := s.take(yearPattern)
	if ok {
		s.store(g, "year")
	}
	return ok
}

func (s *scanner) month() bool {
	g, ok := s.take(monthPattern)
	if ok {
		s.frag["mon"] = month(g[1]).number()
	}
	return ok
}

func (s *scanner) monthDay() bool {
	g, ok := s.take(mdayPattern)
	if ok {
		s.store(g, "mday")
	}
	return ok
}

// 数字だけの並びの桁数ごとの区切り。timeは後ろに小数秒だけが続くときの読み方で、末尾から区切る。
var (
	dateLayouts = map[int][]field{
		2: {{"mday", 2}}, 3: {{"yday", 3}}, 4: {{"mon", 2}, {"mday", 2}}, 5: {{"year", 2}, {"yday", 3}}, 6: {{"year", 2}, {"mon", 2}, {"mday", 2}},
		7: {{"year", 4}, {"yday", 3}}, 8: {{"year", 4}, {"mon", 2}, {"mday", 2}}, 10: {{"year", 4}, {"mon", 2}, {"mday", 2}, {"hour", 2}},
		12: {{"year", 4}, {"mon", 2}, {"mday", 2}, {"hour", 2}, {"min", 2}}, 14: {{"year", 4}, {"mon", 2}, {"mday", 2}, {"hour", 2}, {"min", 2}, {"sec", 2}},
	}
	timeLayouts = map[int][]field{
		2: {{"sec", 2}}, 3: {{"min", 1}, {"sec", 2}}, 4: {{"min", 2}, {"sec", 2}}, 5: {{"hour", 1}, {"min", 2}, {"sec", 2}}, 6: {{"hour", 2}, {"min", 2}, {"sec", 2}},
		7: {{"mday", 1}, {"hour", 2}, {"min", 2}, {"sec", 2}}, 8: {{"mday", 2}, {"hour", 2}, {"min", 2}, {"sec", 2}},
		10: {{"mon", 2}, {"mday", 2}, {"hour", 2}, {"min", 2}, {"sec", 2}}, 12: {{"year", 2}, {"mon", 2}, {"mday", 2}, {"hour", 2}, {"min", 2}, {"sec", 2}},
		14: {{"year", 4}, {"mon", 2}, {"mday", 2}, {"hour", 2}, {"min", 2}, {"sec", 2}},
	}
	clockLayouts = map[int][]field{2: {{"hour", 2}}, 4: {{"hour", 2}, {"min", 2}}, 6: {{"hour", 2}, {"min", 2}, {"sec", 2}}}
)

type field struct {
	key   string
	width int
}

func (s *scanner) layout(fields []field, text string, neg bool) {
	for _, f := range fields {
		v := group{text[:f.width], true}.number()
		if f.key == "year" {
			if neg {
				v.Neg(v)
			}
			if f.width == 4 {
				s.century = false
			}
		}
		s.frag[f.key], text = v, text[f.width:]
	}
}

func (s *scanner) digits() bool {
	g, ok := s.take(digitsPattern)
	if !ok {
		return false
	}
	neg, main, clock, fraction := g[1].text == "-", g[2].text, g[3], g[4]
	if fraction.ok && !clock.ok {
		s.layout(timeLayouts[len(main)], main, neg)
	} else {
		keep := s.century
		s.layout(dateLayouts[len(main)], main, neg)
		if len(main) == 7 {
			s.century = keep
		}
	}
	if clock.ok {
		s.layout(clockLayouts[len(clock.text)], clock.text, false)
	}
	return true
}

func (s *scanner) rest() {
	g, ok := s.take(restPattern)
	if !ok {
		return
	}
	if n := g[1].number(); s.frag.has("hour") && !s.frag.has("mday") && n.Int64() >= 1 && n.Int64() <= 31 {
		s.frag["mday"] = n
	}
}

const digitSet = "0123456789"

// leadingNumber 符号を含めた最初の数と、その後ろに文字が残るかを返す。
func leadingNumber(g group, signs string) (text string, trailing bool) {
	i := strings.IndexAny(g.text, digitSet+signs)
	if i < 0 {
		return "", false
	}
	t := g.text[i:]
	end := 0
	if strings.ContainsRune(signs, rune(t[0])) {
		end = 1
	}
	for end < len(t) && strings.IndexByte(digitSet, t[end]) >= 0 {
		end++
	}
	return t[:end], end < len(t)
}

func looksLikeYear(g group) bool { return g.ok && (strings.HasPrefix(g.text, "'") || len(g.text) > 2) }

// assign date_parse.cのs3e。桁数と引用符から、年月日の並びを入れ替えて割り当てる。
func (s *scanner) assign(y, m, d group, bc bool) {
	y, m, d = reorder(y, m, d)
	if text, _ := leadingNumber(y, "+-"); y.ok && text != "" {
		if signed := strings.ContainsAny(text[:1], "+-"); signed || len(text) > 2 {
			s.century = false
		}
		s.frag["year"] = group{strings.TrimPrefix(text, "+"), true}.number()
	}
	if bc {
		s.bc = true
	}
	for k, g := range map[string]group{"mon": m, "mday": d} {
		if text, _ := leadingNumber(g, ""); g.ok && text != "" {
			s.frag[k] = group{text, true}.number()
		}
	}
}

func reorder(y, m, d group) (year, month, day group) {
	if y.ok && m.ok && !d.ok {
		y, m, d = d, y, m
	}
	if !y.ok && looksLikeYear(d) {
		y, d = d, group{}
	}
	if y.ok {
		if text, trailing := leadingNumber(y, "+-"); trailing {
			y, d = d, group{text, true}
		}
	}
	if looksLikeYear(m) {
		y, m, d = m, d, y
	}
	if looksLikeYear(d) {
		y, d = d, y
	}
	return y, m, d
}
