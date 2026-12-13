package rubycompat

import "fmt"

// Error 移植元で発生する例外。クラス名は監査ログと分割のエラー詳細に残る。
type Error struct{ Class, Message string }

func (e *Error) Error() string { return e.Message }

// Errorf 例外を作る。
func Errorf(class, format string, args ...any) error {
	return &Error{class, fmt.Sprintf(format, args...)}
}

// ArgumentErrorf ArgumentErrorを作る。
func ArgumentErrorf(format string, args ...any) error {
	return Errorf("ArgumentError", format, args...)
}
