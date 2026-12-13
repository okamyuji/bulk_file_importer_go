package store

import (
	"context"
	"time"
)

// User 利用者。
type User struct {
	ID                             int64
	Email, Name, EncryptedPassword string
}

func (d *DB) user(ctx context.Context, where string, arg any) (User, error) {
	var u User
	err := d.App.QueryRowContext(ctx, "SELECT id, email, COALESCE(name, ''), encrypted_password FROM users WHERE "+where+" ORDER BY id LIMIT 1", arg).
		Scan(&u.ID, &u.Email, &u.Name, &u.EncryptedPassword)
	return u, err
}

// UserByID 主キーで探す。
func (d *DB) UserByID(ctx context.Context, id int64) (User, error) { return d.user(ctx, "id = ?", id) }

// UserByEmail メールアドレスで探す。大文字小文字とアクセント記号は照合順序に従って無視される。
func (d *DB) UserByEmail(ctx context.Context, email string) (User, error) {
	return d.user(ctx, "email = ?", email)
}

// CreateUser 利用者を登録する。
func (d *DB) CreateUser(ctx context.Context, u User) (User, error) {
	now := Now()
	var err error
	u.ID, err = insert(ctx, d.App, "users", Set{"email", u.Email, "encrypted_password", u.EncryptedPassword, "name", u.Name, "created_at", now, "updated_at", now})
	return u, err
}

// TokenRevoked 失効済みのトークンかどうか。
func (d *DB) TokenRevoked(ctx context.Context, jti string) (bool, error) {
	var found bool
	err := d.App.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM jwt_denylists WHERE jti = ?)", jti).Scan(&found)
	return found, err
}

// RevokeToken トークンを失効させる。失効済みなら何もしない。
func (d *DB) RevokeToken(ctx context.Context, jti string, exp time.Time) error {
	revoked, err := d.TokenRevoked(ctx, jti)
	if err != nil || revoked {
		return err
	}
	now := Now()
	if _, err = insert(ctx, d.App, "jwt_denylists", Set{"jti", jti, "exp", exp.UTC(), "created_at", now, "updated_at", now}); IsDuplicate(err) {
		return nil
	}
	return err
}
