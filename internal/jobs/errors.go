package jobs

import (
	"database/sql/driver"
	"errors"
	"net"
	"strings"

	"github.com/aws/smithy-go"
	"github.com/go-sql-driver/mysql"

	"github.com/okamyuji/bulk_file_importer_go/internal/importer"
	"github.com/okamyuji/bulk_file_importer_go/internal/rcsv"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

var mysqlClasses = map[uint16]string{
	1048: "ActiveRecord::NotNullViolation",
	1062: "ActiveRecord::RecordNotUnique",
	1205: "ActiveRecord::LockWaitTimeout",
	1213: "ActiveRecord::Deadlocked",
	1264: "ActiveRecord::RangeError",
	1406: "ActiveRecord::ValueTooLong",
	1451: "ActiveRecord::InvalidForeignKey",
	1452: "ActiveRecord::InvalidForeignKey",
}

// rubyError 失敗を移植元と同じクラス名と文言に直す。
func rubyError(err error) *rubycompat.Error {
	if e, ok := errors.AsType[*rubycompat.Error](err); ok {
		return e
	}
	if e, ok := errors.AsType[*rcsv.MalformedError](err); ok {
		return &rubycompat.Error{Class: "CSV::MalformedCSVError", Message: e.Error()}
	}
	if e, ok := errors.AsType[*mysql.MySQLError](err); ok {
		class, known := mysqlClasses[e.Number]
		if !known {
			class = "ActiveRecord::StatementInvalid"
		}
		return &rubycompat.Error{Class: class, Message: store.Message(e)}
	}
	if e, ok := errors.AsType[smithy.APIError](err); ok {
		return &rubycompat.Error{Class: "Aws::S3::Errors::" + strings.ReplaceAll(e.ErrorCode(), ".", ""), Message: e.ErrorMessage()}
	}
	return &rubycompat.Error{Class: plainClass(err), Message: err.Error()}
}

// publicMessage 利用者に見せる文言。文面を残すのは入力の誤りだけで、ほかは接続先や設定を含み得るのでクラス名にする。
func publicMessage(err error) string {
	e := rubyError(err)
	if e.Class == importer.InputError {
		return e.Message
	}
	return e.Class
}

// plainClass DBやS3が返したエラー番号を持たない失敗の、移植元でのクラス名。
func plainClass(err error) string {
	switch {
	case errors.Is(err, store.ErrStale):
		return "ActiveRecord::StaleObjectError"
	case errors.Is(err, store.ErrNotFound):
		return "ActiveRecord::RecordNotFound"
	case errors.Is(err, driver.ErrBadConn), errors.Is(err, mysql.ErrInvalidConn):
		return "ActiveRecord::ConnectionNotEstablished"
	}
	if _, ok := errors.AsType[*smithy.OperationError](err); ok {
		return "Seahorse::Client::NetworkingError"
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return "ActiveRecord::ConnectionNotEstablished"
	}
	return "StandardError"
}
