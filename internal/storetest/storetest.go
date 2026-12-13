// Package storetest テストごとに使い捨てのデータベースを用意する。
package storetest

import (
	"os"
	"strings"
	"testing"

	"github.com/okamyuji/bulk_file_importer_go/internal/config"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
	"github.com/okamyuji/bulk_file_importer_go/internal/uuid"
)

// Open 空のデータベースを作り、テストの終わりに消す。TEST_DB_ADDRがなければテストを飛ばす。
func Open(t *testing.T) (*store.DB, config.Config) {
	t.Helper()
	addr := os.Getenv("TEST_DB_ADDR")
	if addr == "" {
		t.Skip("TEST_DB_ADDR is not set")
	}
	c := config.Config{Env: "test", DBAddr: addr, DBUser: "root", DBPassword: os.Getenv("TEST_DB_PASSWORD"),
		DatabaseName: "bfi_test_" + strings.ReplaceAll(uuid.New(), "-", "")[:12]}
	c.DBPool, c.JobProcesses, c.JobThreads = 10, 1, 4
	if err := store.Prepare(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		app, queue, cable := store.Names(c)
		for _, name := range []string{queue, cable, app} {
			if _, err := db.App.Exec("DROP DATABASE " + name); err != nil {
				t.Error(err)
			}
		}
		db.Close()
	})
	return db, c
}
