// Package tasks コマンドラインから動かす保守用のタスク。
package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/okamyuji/bulk_file_importer_go/internal/config"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const privileges = "SELECT, INSERT, UPDATE, DELETE"

// GrantAppUser 読み書きだけができるDBの利用者を作るか、パスワードを更新する。
func GrantAppUser(ctx context.Context, w io.Writer, c config.Config, db *sql.DB, username, password string) error {
	for _, v := range [][2]string{{"DATABASE_APP_USERNAME", username}, {"DATABASE_APP_PASSWORD", password}} {
		if strings.TrimSpace(v[1]) == "" {
			return errors.New(v[0] + " is not set")
		}
	}
	var current string
	if err := db.QueryRowContext(ctx, "SELECT SUBSTRING_INDEX(CURRENT_USER(), '@', 1)").Scan(&current); err != nil {
		return err
	}
	if current == username {
		return errors.New("DATABASE_APP_USERNAME must differ from the connecting user")
	}
	run := func(query string, args ...any) error {
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			return errors.New(strings.ReplaceAll(store.Message(err), password, "[FILTERED]"))
		}
		return nil
	}
	if err := run("CREATE USER IF NOT EXISTS ?@'%' IDENTIFIED BY ?", username, password); err != nil {
		return err
	}
	if err := run("ALTER USER ?@'%' IDENTIFIED BY ?", username, password); err != nil {
		return err
	}
	app, queue, cable := store.Names(c)
	// 移植元が使うキャッシュ用のデータベースにも、同じ利用者で読み書きできるようにする。
	names := []string{app, app + "_cache", queue, cable}
	// GRANTではデータベース名の_と%がワイルドカードになる。
	escape := strings.NewReplacer("`", "``", `\`, `\\`, "_", `\_`, "%", `\%`)
	for _, name := range names {
		if err := run("GRANT "+privileges+" ON `"+escape.Replace(name)+"`.* TO ?@'%'", username); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "Granted %s on %s\n", privileges, strings.Join(names, ", "))
	return err
}
