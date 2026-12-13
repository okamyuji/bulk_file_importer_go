package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"strings"

	"github.com/go-sql-driver/mysql"

	"github.com/okamyuji/bulk_file_importer_go/internal/config"
)

//go:embed schema/*.sql
var schemas embed.FS

// Prepare データベースがなければ作り、空ならテーブルを作る。作成済みのデータベースには触れない。
func Prepare(ctx context.Context, c config.Config) error {
	app, queue, cable := Names(c)
	for _, t := range [][2]string{{app, "app"}, {queue, "queue"}, {cable, "cable"}} {
		if err := prepare(ctx, c, t[0], t[1]); err != nil {
			return fmt.Errorf("%s: %w", t[0], err)
		}
	}
	return nil
}

func prepare(ctx context.Context, c config.Config, name, schema string) error {
	dsn := DSN(c, "")
	dsn.MultiStatements = true
	connector, err := mysql.NewConnector(dsn)
	if err != nil {
		return err
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	var tables int
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = ?", name).Scan(&tables); err != nil || tables > 0 {
		return err
	}
	quoted := "`" + strings.ReplaceAll(name, "`", "``") + "`"
	ddl, err := schemas.ReadFile("schema/" + schema + ".sql")
	if err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "CREATE DATABASE IF NOT EXISTS "+quoted+" DEFAULT CHARACTER SET utf8mb4; USE "+quoted+"; SET FOREIGN_KEY_CHECKS = 0; "+string(ddl)); err != nil {
		return err
	}
	now := Now()
	_, err = conn.ExecContext(ctx, "INSERT INTO ar_internal_metadata VALUES ('environment', ?, ?, ?)", c.Env, now, now)
	return err
}
