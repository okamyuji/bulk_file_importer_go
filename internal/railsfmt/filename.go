package railsfmt

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
)

//go:embed approximations.json
var approximationsJSON []byte

var approximations = func() map[string]string {
	m := map[string]string{}
	if err := json.Unmarshal(approximationsJSON, &m); err != nil {
		panic(err)
	}
	return m
}()

var (
	// ブラウザはファイル名中の引用符を%22で送るが、バックスラッシュで逃がす実装もある。
	filenameParam = regexp.MustCompile(`(?i);\s*(filename\*?)\s*=\s*(?:"((?:\\.|[^"\\])*)"|([^;\s]*))`)
	ieEscape      = regexp.MustCompile(`\\(.)`)
)

// UploadFilename Content-Dispositionから元のファイル名を取り出す。filenameがなければfalseを返す。
func UploadFilename(disposition string) (string, bool) {
	var plain, star string
	var found bool
	for _, m := range filenameParam.FindAllStringSubmatch(disposition, -1) {
		v := m[3]
		if m[2] != "" {
			v = ieEscape.ReplaceAllStringFunc(m[2], func(e string) string {
				if e == `\"` {
					return `"`
				}
				return e
			})
		}
		found = true
		if strings.HasSuffix(m[1], "*") {
			star = v
		} else {
			plain = v
		}
	}
	if parts := strings.SplitN(star, "'", 3); len(parts) == 3 {
		plain = parts[2]
	}
	return baseName(plain), found
}

func baseName(name string) string {
	if s, err := url.PathUnescape(name); err == nil {
		name = s
	}
	name = strings.TrimRight(name, `/\`)
	return name[strings.LastIndexAny(name, `/\`)+1:]
}

var unsafeInFilename = strings.NewReplacer("\u202e", "-", "%", "-", "$", "-", "|", "-", ":", "-", ";", "-", "/", "-", "<", "-", ">", "-", "?", "-", "*", "-", `"`, "-", "\t", "-", "\r", "-", "\n", "-", `\`, "-")

// AttachmentDisposition S3に保存するContent-Disposition。
func AttachmentDisposition(name string) string {
	name = unsafeInFilename.Replace(rubycompat.Strip(strings.ToValidUTF8(name, "\ufffd")))
	var ascii strings.Builder
	for _, r := range name {
		switch a, ok := approximations[string(r)]; {
		case r < 0x80:
			ascii.WriteRune(r)
		case ok:
			ascii.WriteString(a)
		default:
			ascii.WriteByte('?')
		}
	}
	return `attachment; filename="` + percentEncode(ascii.String(), " !#$+.^_`|~-") + `"; filename*=UTF-8''` + percentEncode(name, "!#$&+.^_`|~-")
}

func percentEncode(s, safe string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || strings.IndexByte(safe, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
