// Package audit 監査ログとアプリのログを1行ずつ書き出す。
package audit

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
)

const maxStringChars = 300

// CSVの行、パスワード、トークンは監査ログに残さない。
var secretKeys = []string{"password", "token", "jwt", "secret", "csv_body", "rows", "raw"}

// Current 1つのリクエストまたはジョブに付く文脈。
type Current struct {
	RequestID            string
	UserID, FileImportID int64
	tag                  string
}

type currentKey struct{}

// With 文脈を持つcontextを作る。tagは各行の先頭に付く。
func With(ctx context.Context, requestID, tag string) (context.Context, *Current) {
	c := &Current{RequestID: requestID, tag: tag}
	return context.WithValue(ctx, currentKey{}, c), c
}

// From contextの文脈を返す。なければ空の文脈を返す。
func From(ctx context.Context) *Current {
	if c, ok := ctx.Value(currentKey{}).(*Current); ok {
		return c
	}
	return &Current{}
}

// Logger 重要度で絞り込むロガー。
type Logger struct {
	mu    sync.Mutex
	w     io.Writer
	level int
}

const (
	levelInfo = iota
	levelWarn
	levelError
)

// New levelはRAILS_LOG_LEVELの値。
func New(w io.Writer, level string) *Logger {
	l := &Logger{w: w}
	switch level {
	case "warn":
		l.level = levelWarn
	case "error", "fatal", "unknown":
		l.level = levelError
	}
	return l
}

func (l *Logger) write(ctx context.Context, level int, message string) {
	if level < l.level {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.w, "%s%s\n", From(ctx).tag, message)
}

// Info 通常の記録。
func (l *Logger) Info(ctx context.Context, format string, args ...any) {
	l.write(ctx, levelInfo, fmt.Sprintf(format, args...))
}

// Warn 処理は続けられる異常。
func (l *Logger) Warn(ctx context.Context, format string, args ...any) {
	l.write(ctx, levelWarn, fmt.Sprintf(format, args...))
}

// Error 処理が失敗した異常。
func (l *Logger) Error(ctx context.Context, format string, args ...any) {
	l.write(ctx, levelError, fmt.Sprintf(format, args...))
}

// Event 監査イベントを書く。payloadは名前と値を交互に並べる。
func (l *Logger) Event(ctx context.Context, name string, payload ...any) {
	cur := From(ctx)
	var b bytes.Buffer
	b.WriteString("AUDIT {")
	field := func(key string, value any) {
		if b.Bytes()[b.Len()-1] != '{' {
			b.WriteByte(',')
		}
		b.Write(railsfmt.HTMLSafeJSON(key))
		b.WriteByte(':')
		b.Write(railsfmt.HTMLSafeJSON(value))
	}
	if cur.RequestID != "" {
		field("request_id", cur.RequestID)
	}
	if cur.UserID != 0 {
		field("user_id", cur.UserID)
	}
	if cur.FileImportID != 0 {
		field("file_import_id", cur.FileImportID)
	}
	field("event", name)
	field("at", railsfmt.Time{Time: time.Now()})
	for pair := range slices.Chunk(payload, 2) {
		key, _ := pair[0].(string)
		value := pair[1]
		if slices.Contains(secretKeys, key) {
			value = "[REDACTED]"
		} else if s, ok := value.(string); ok && utf8.RuneCountInString(s) > maxStringChars {
			value = Truncate(s, maxStringChars) + "…"
		}
		field(key, value)
	}
	b.WriteByte('}')
	l.write(ctx, levelInfo, b.String())
}

// Truncate 先頭からn文字を返す。
func Truncate(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
