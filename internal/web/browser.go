package web

import (
	"regexp"
	"strconv"
	"strings"
)

// supportedBrowsers Railsのallow_browser versions: :modernが求める最低のバージョン。先に一致した規則を使う。
var supportedBrowsers = []struct {
	pattern      *regexp.Regexp
	major, minor int
}{
	{regexp.MustCompile(`Edge/|Vivaldi/|PlayStation|PLAYSTATION`), 0, 0},
	{regexp.MustCompile(`MSIE ([\d.]+)|Trident.+rv:([\d.]+)`), 1 << 30, 0},
	{regexp.MustCompile(`OPR/([\d.]+)|^Opera/.*Version/([\d.]+)`), 106, 0},
	{regexp.MustCompile(`AppleWebKit/.* (?:Chrome|CriOS)/([\d.]+)`), 120, 0},
	{regexp.MustCompile(`Firefox/([\d.]+)`), 121, 0},
	{regexp.MustCompile(`Android`), 0, 0},
	{regexp.MustCompile(`AppleWebKit/.* Version/([\d.]+)`), 17, 2},
	{regexp.MustCompile(`(?:iPhone|iPad|iPod).* OS ([\d_]+) like Mac OS X.*AppleWebKit/`), 17, 2},
}

// outdatedBrowser ログインを断る古いブラウザかどうか。名乗らないクライアントとボットは通す。
func outdatedBrowser(userAgent string) bool {
	if strings.Contains(strings.ToLower(userAgent), "bot") {
		return false
	}
	for _, b := range supportedBrowsers {
		m := b.pattern.FindStringSubmatch(userAgent)
		if m == nil {
			continue
		}
		version := strings.Split(strings.ReplaceAll(strings.Join(m[1:], ""), "_", "."), ".")
		major, _ := strconv.Atoi(version[0])
		minor := 0
		if len(version) > 1 {
			minor, _ = strconv.Atoi(version[1])
		}
		return major < b.major || major == b.major && minor < b.minor
	}
	return false
}
