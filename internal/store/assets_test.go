package store_test

import (
	"math/big"
	"testing"

	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
	"github.com/okamyuji/bulk_file_importer_go/internal/storetest"
)

func TestUpsertRowsReportsRejectedValuesLikeRuby(t *testing.T) {
	db, _ := storetest.Open(t)
	ctx := t.Context()
	user, err := db.CreateUser(ctx, store.User{Email: "a@example.com", Name: "a", EncryptedPassword: "x"})
	if err != nil {
		t.Fatal(err)
	}
	f := &store.FileImport{UserID: user.ID, FileName: "a.csv", InputKind: "csv", TargetKind: "sales_record", Status: store.Pending, IdempotencyKey: "k"}
	if err := db.CreateImport(ctx, f); err != nil {
		t.Fatal(err)
	}
	columns := []string{"recorded_on", "customer_code", "product_code", "quantity", "unit_price", "amount", "idempotency_key", "file_import_id", "created_at", "updated_at"}
	for _, c := range []struct{ quantity, price, want string }{
		{"2147483647", "1.5", ""},
		{"0", "-0.01", ""},
		{"2147483648", "1", "2147483648 is out of range for ActiveModel::Type::Integer with limit 4 bytes"},
		{"99999999999999999999", "NaN", "99999999999999999999 is out of range for ActiveModel::Type::Integer with limit 4 bytes"},
		{"1", "1e999", "Mysql2::Error: Out of range value for column 'unit_price' at row 1"},
		{"1", "NaN", "Mysql2::Error: Unknown column 'NaN' in 'field list'"},
		{"1", "-Infinity", "Mysql2::Error: Unknown column 'Infinity' in 'field list'"},
	} {
		quantity, _ := new(big.Int).SetString(c.quantity, 10)
		price, err := rubycompat.ParseDecimal(c.price)
		if err != nil {
			t.Fatal(err)
		}
		now := store.Now()
		err = db.UpsertRows(ctx, "sales_records", columns, [][]any{{"2026-01-01", "C", "P", quantity, price, price, c.quantity + c.price, f.ID, now, now}})
		got := ""
		if err != nil {
			got = store.Message(err)
		}
		if got != c.want || store.Rejected(err) != (c.want != "") {
			t.Errorf("quantity %s, price %s: %q, want %q", c.quantity, c.price, got, c.want)
		}
	}
	if err := db.UpsertRows(ctx, "missing", []string{"a"}, [][]any{{1}}); !store.Rejected(err) {
		t.Errorf("err = %v", err)
	}
}
