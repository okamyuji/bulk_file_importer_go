// Package store 移植元と同じテーブルを読み書きする。
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/okamyuji/bulk_file_importer_go/internal/config"
)

// ErrStale 別の実行が先に同じ行を更新した。
var ErrStale = errors.New("Attempted to update a stale object: FileImportChunk.")

// ErrNotFound 対象の行がない。
var ErrNotFound = sql.ErrNoRows

const duplicateEntry = 1062

// DB 用途ごとに分かれた3つのデータベース。
type DB struct{ App, Queue, Cable *sql.DB }

// DSN 指定したデータベースへの接続設定。nameが空ならデータベースを選ばない。
func DSN(c config.Config, name string) *mysql.Config {
	d := mysql.NewConfig()
	d.Net, d.Addr, d.User, d.Passwd, d.DBName = "tcp", c.DBAddr, c.DBUser, c.DBPassword, name
	d.Collation = "utf8mb4_0900_ai_ci"
	d.ParseTime = true
	// 1バッチ100行の書き込みで、準備文の往復を省く。
	d.InterpolateParams = true
	d.Params = map[string]string{"sql_mode": "'STRICT_ALL_TABLES'"}
	// 再接続のたびに出るドライバー自身のログは、呼び出し側が記録するエラーと重なる。
	d.Logger = log.New(io.Discard, "", 0)
	return d
}

func open(c config.Config, name string) (*sql.DB, error) {
	connector, err := mysql.NewConnector(DSN(c, name))
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(c.DBPool * c.JobProcesses)
	db.SetMaxIdleConns(c.DBPool * c.JobProcesses)
	db.SetConnMaxIdleTime(5 * time.Minute)
	return db, nil
}

// Names 用途ごとのデータベース名。
func Names(c config.Config) (app, queue, cable string) {
	return c.DatabaseName, c.DatabaseName + "_queue", c.DatabaseName + "_cable"
}

// Open 接続プールを用意する。
func Open(c config.Config) (*DB, error) {
	app, queue, cable := Names(c)
	var d DB
	for _, t := range []struct {
		dst  **sql.DB
		name string
	}{{&d.App, app}, {&d.Queue, queue}, {&d.Cable, cable}} {
		db, err := open(c, t.name)
		if err != nil {
			return nil, err
		}
		*t.dst = db
	}
	return &d, nil
}

// Close 接続を閉じる。
func (d *DB) Close() error { return errors.Join(d.App.Close(), d.Queue.Close(), d.Cable.Close()) }

// Now DBに残る精度に丸めた現在時刻。
func Now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

// IsDuplicate 一意制約違反かどうか。
func IsDuplicate(err error) bool {
	e, ok := errors.AsType[*mysql.MySQLError](err)
	return ok && e.Number == duplicateEntry
}

// Message 移植元がerror_detailsに残すのと同じ形のDBエラーの文言。
func Message(err error) string {
	if e, ok := errors.AsType[*mysql.MySQLError](err); ok {
		return "Mysql2::Error: " + e.Message
	}
	return err.Error()
}

// InTx fを1つのトランザクションで実行する。
func InTx(ctx context.Context, db *sql.DB, f func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Execer DBまたはトランザクション。
type Execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Set 更新する列と値。
type Set []any

func (s Set) clause() (string, []any) {
	var cols []string
	var args []any
	for i := 0; i+1 < len(s); i += 2 {
		cols = append(cols, fmt.Sprintf("`%s` = ?", s[i]))
		args = append(args, s[i+1])
	}
	return strings.Join(cols, ", "), args
}

func insert(ctx context.Context, db Execer, table string, s Set) (int64, error) {
	var cols []string
	var args []any
	for i := 0; i+1 < len(s); i += 2 {
		cols = append(cols, fmt.Sprintf("`%s`", s[i]))
		args = append(args, s[i+1])
	}
	res, err := db.ExecContext(ctx, "INSERT INTO "+table+" ("+strings.Join(cols, ", ")+") VALUES (?"+strings.Repeat(", ?", len(args)-1)+")", args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
