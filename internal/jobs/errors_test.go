package jobs

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/aws/smithy-go"
	"github.com/go-sql-driver/mysql"

	"github.com/okamyuji/bulk_file_importer_go/internal/importer"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

func TestRubyErrorUsesTheOriginalClassAndMessage(t *testing.T) {
	for _, c := range []struct {
		err            error
		class, message string
	}{
		{rubycompat.Errorf("IOError", "short"), "IOError", "short"},
		{fmt.Errorf("wrapped: %w", rubycompat.Errorf("IOError", "short")), "IOError", "short"},
		{&mysql.MySQLError{Number: 1213, Message: "Deadlock"}, "ActiveRecord::Deadlocked", "Mysql2::Error: Deadlock"},
		{&mysql.MySQLError{Number: 9999, Message: "other"}, "ActiveRecord::StatementInvalid", "Mysql2::Error: other"},
		{&smithy.GenericAPIError{Code: "Some.Code", Message: "gone"}, "Aws::S3::Errors::SomeCode", "gone"},
		{store.ErrStale, "ActiveRecord::StaleObjectError", store.ErrStale.Error()},
		{store.ErrNotFound, "ActiveRecord::RecordNotFound", store.ErrNotFound.Error()},
		{driver.ErrBadConn, "ActiveRecord::ConnectionNotEstablished", driver.ErrBadConn.Error()},
		{mysql.ErrInvalidConn, "ActiveRecord::ConnectionNotEstablished", mysql.ErrInvalidConn.Error()},
		{&net.OpError{Op: "dial", Err: errors.New("refused")}, "ActiveRecord::ConnectionNotEstablished", "dial: refused"},
		{&smithy.OperationError{ServiceID: "S3", OperationName: "GetObject", Err: errors.New("refused")}, "Seahorse::Client::NetworkingError", "operation error S3: GetObject, refused"},
		{errors.New("plain"), "StandardError", "plain"},
	} {
		if got := rubyError(c.err); got.Class != c.class || got.Message != c.message {
			t.Errorf("rubyError(%v) = %s: %s, want %s: %s", c.err, got.Class, got.Message, c.class, c.message)
		}
	}
}

func TestPublicMessageHidesEverythingButInputErrors(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want string
	}{
		{rubycompat.Errorf(importer.InputError, "binary file is empty"), "binary file is empty"},
		{rubycompat.ArgumentErrorf("missing required parameter params[:bucket]"), "ArgumentError"},
		{&mysql.MySQLError{Number: 1213, Message: "Deadlock found on 10.0.0.1"}, "ActiveRecord::Deadlocked"},
	} {
		if got := publicMessage(tt.err); got != tt.want {
			t.Errorf("publicMessage(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}
