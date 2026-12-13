// Package cable Action Cableの通知をDB経由で受け渡す。
package cable

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const (
	retention     = 24 * time.Hour
	trimBatch     = 100
	writesPerTrim = trimBatch / 2
)

// ImportStream 取り込みの進み具合を流すチャネルの名前。
func ImportStream(importID int64) string {
	return "file_import:" + base64.RawURLEncoding.EncodeToString([]byte("gid://bulk-file-importer/FileImport/"+strconv.FormatInt(importID, 10)))
}

func streamHash(stream string) int64 {
	sum := sha256.Sum256([]byte(stream))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}

// Broadcast 通知を1件書き込む。
func Broadcast(ctx context.Context, db *sql.DB, stream string, message any) error {
	if _, err := db.ExecContext(ctx, "INSERT INTO solid_cable_messages (created_at, channel, payload, channel_hash) VALUES (?, ?, ?, ?)",
		store.Now(), []byte(stream), railsfmt.HTMLSafeJSON(message), streamHash(stream)); err != nil {
		return err
	}
	if rand.IntN(writesPerTrim) == 0 {
		return Trim(ctx, db)
	}
	return nil
}

// Trim 保存期間を過ぎた通知を消す。1回に消す件数は書き込みの増え方の2倍にあたる。
func Trim(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, "DELETE FROM solid_cable_messages WHERE created_at < ? LIMIT ?", store.Now().Add(-retention), trimBatch)
	return err
}
