package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func load(t *testing.T, dir string, m map[string]string) Config {
	t.Helper()
	c, err := Load(env(m), dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLoadProduction(t *testing.T) {
	c := load(t, t.TempDir(), map[string]string{
		"RAILS_ENV": "production", "S3_BUCKET": "b", "FRONTEND_ORIGIN": "https://a.example,https://b.example", "SECRET_KEY_BASE": "base",
		"DB_USERNAME": "fallback", "DATABASE_PASSWORD": "p@ss:/word", "DB_HOST": "db", "PORT": "8080",
	})
	if c.DatabaseName != "bulk_file_importer" || c.DBUser != "fallback" || c.DBPassword != "p@ss:/word" || c.DBAddr != "db:3306" {
		t.Errorf("database settings = %+v", c)
	}
	if c.JWTSecret != "base" || c.Port != "8080" || len(c.FrontendOrigins) != 2 || !c.Production || c.S3Endpoint != "" {
		t.Errorf("config = %+v", c)
	}
	if c := load(t, t.TempDir(), map[string]string{"SECRET_KEY_BASE": "base", "DEVISE_JWT_SECRET_KEY": ""}); c.JWTSecret != "base" {
		t.Errorf("an empty JWT secret gives %q", c.JWTSecret)
	}
	if c.StorageService != "amazon" || c.LogLevel != "info" {
		t.Errorf("service = %s, level = %s", c.StorageService, c.LogLevel)
	}
}

func TestLoadPrefersDatabaseVariablesInProduction(t *testing.T) {
	m := map[string]string{"RAILS_ENV": "production", "S3_BUCKET": "b", "FRONTEND_ORIGIN": "o", "SECRET_KEY_BASE": "base",
		"DATABASE_NAME": "n", "DATABASE_USERNAME": "u", "DB_USERNAME": "x", "DATABASE_HOST": "h", "DATABASE_PORT": "1", "DEVISE_JWT_SECRET_KEY": "jwt"}
	if c := load(t, t.TempDir(), m); c.DatabaseName != "n" || c.DBUser != "u" || c.DBAddr != "h:1" || c.JWTSecret != "jwt" {
		t.Errorf("config = %+v", c)
	}
	delete(m, "DATABASE_USERNAME")
	delete(m, "DB_USERNAME")
	if c := load(t, t.TempDir(), m); c.DBUser != "admin" || c.DBPassword != "" {
		t.Errorf("defaults = %+v", c)
	}
}

func TestLoadDevelopmentDefaults(t *testing.T) {
	c := load(t, t.TempDir(), nil)
	if c.Env != "development" || c.DatabaseName != "bulk_file_importer_development" || c.DBUser != "root" || c.DBPassword != "password" ||
		c.DBAddr != "127.0.0.1:3306" || c.S3Bucket != "bulk-file-importer-dev" || c.S3Endpoint != "http://localhost:4566" ||
		c.FrontendOrigins[0] != "http://localhost:5173" || c.Port != "3000" || c.StorageService != "amazon_minio" || c.JWTSecret == "" {
		t.Errorf("config = %+v", c)
	}
}

func TestLoadRejectsMissingProductionSettings(t *testing.T) {
	for name, c := range map[string]struct {
		env  map[string]string
		want string
	}{
		"both":   {map[string]string{"RAILS_ENV": "production", "S3_BUCKET": " "}, "S3_BUCKET, FRONTEND_ORIGIN未設定"},
		"origin": {map[string]string{"RAILS_ENV": "production", "S3_BUCKET": "b"}, "FRONTEND_ORIGIN未設定"},
		"secret": {map[string]string{"RAILS_ENV": "production", "S3_BUCKET": "b", "FRONTEND_ORIGIN": "o"}, "SECRET_KEY_BASEまたはRAILS_MASTER_KEY未設定"},
		"master key": {map[string]string{"RAILS_ENV": "production", "S3_BUCKET": "b", "FRONTEND_ORIGIN": "o", "RAILS_MASTER_KEY": "not-a-real-key"},
			"RAILS_MASTER_KEYで復号するsecret_key_baseがありません。config/credentials.yml.encを置くか、SECRET_KEY_BASEを設定してください"},
		"number": {map[string]string{"JOB_THREADS": "x"}, `JOB_THREADSは正の整数で指定してください: "x"`},
	} {
		if _, err := Load(env(c.env), t.TempDir()); err == nil || err.Error() != c.want {
			t.Errorf("%s: err = %v, want %s", name, err, c.want)
		}
	}
}

// railsCredentials Railsのcredentials:editと同じ形式のファイルを作る。
func railsCredentials(t *testing.T, key []byte, yaml string) string {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	size := []byte{byte(len(yaml) + 5)}
	if len(yaml) > 122 {
		size = []byte{2, byte(len(yaml)), byte(len(yaml) >> 8)}
	}
	marshaled := "\x04\bI\"" + string(size) + yaml + "\x06:\x06ET"
	sealed := aead.Seal(nil, nonce, []byte(marshaled), nil)
	tag := len(sealed) - aead.Overhead()
	encode := base64.StdEncoding.EncodeToString
	return encode(sealed[:tag]) + "--" + encode(nonce) + "--" + encode(sealed[tag:])
}

func TestLoadReadsRailsCredentials(t *testing.T) {
	key, wrong := make([]byte, 16), make([]byte, 16)
	rand.Read(key)
	rand.Read(wrong)
	m := map[string]string{"RAILS_ENV": "production", "S3_BUCKET": "b", "FRONTEND_ORIGIN": "o", "RAILS_MASTER_KEY": hex.EncodeToString(key)}
	const secret = "secret_key_base: plain-words-for-the-test\n"
	for _, c := range [][2]string{
		{"credentials.yml.enc", "# aws:\n#   access_key_id: 123\n\n" + secret},
		{"credentials/production.yml.enc", secret},
		// 長さを表すバイトに改行と同じ10が入る。
		{"credentials.yml.enc", secret + "#" + strings.Repeat("a", 522-len(secret)-1)},
	} {
		path, yaml := c[0], c[1]
		dir := t.TempDir()
		file := filepath.Join(dir, "config", path)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(railsCredentials(t, key, yaml)), 0o600); err != nil {
			t.Fatal(err)
		}
		if c := load(t, dir, m); c.SecretKeyBase != "plain-words-for-the-test" || c.JWTSecret != c.SecretKeyBase {
			t.Errorf("%s: secrets were not read: %+v", path, c)
		}
		m2 := map[string]string{"RAILS_ENV": "production", "S3_BUCKET": "b", "FRONTEND_ORIGIN": "o", "RAILS_MASTER_KEY": hex.EncodeToString(wrong)}
		if _, err := Load(env(m2), dir); err == nil {
			t.Errorf("%s: a wrong master key must be rejected", path)
		}
	}
}

func TestConcurrency(t *testing.T) {
	for name, c := range map[string]struct {
		files                    map[string]string
		env                      map[string]string
		threads, processes, pool int
	}{
		"v2 quota":      {files: map[string]string{"cpu.max": "150000 100000\n"}, threads: 2, processes: 1, pool: 4},
		"v2 large":      {files: map[string]string{"cpu.max": "1600000 100000"}, threads: 8, processes: 4, pool: 10},
		"v1 quota":      {files: map[string]string{"cpu/cpu.cfs_quota_us": "400000", "cpu/cpu.cfs_period_us": "100000"}, threads: 4, processes: 2, pool: 6},
		"unlimited":     {files: map[string]string{"cpu.max": "max 100000"}, threads: 6, processes: 3, pool: 8},
		"v1 unlimited":  {files: map[string]string{"cpu/cpu.cfs_quota_us": "-1", "cpu/cpu.cfs_period_us": "100000"}, threads: 6, processes: 3, pool: 8},
		"v1 no quota":   {files: map[string]string{"cpu/cpu.cfs_quota_us": "0", "cpu/cpu.cfs_period_us": "100000"}, threads: 6, processes: 3, pool: 8},
		"v1 no period":  {files: map[string]string{"cpu/cpu.cfs_quota_us": "100000", "cpu/cpu.cfs_period_us": "0"}, threads: 6, processes: 3, pool: 8},
		"lowest values": {env: map[string]string{"JOB_THREADS": "1", "JOB_CONCURRENCY": "1", "DB_POOL": "1"}, threads: 1, processes: 1, pool: 1},
		"environment":   {env: map[string]string{"JOB_THREADS": "3", "JOB_CONCURRENCY": "5", "RAILS_MAX_THREADS": "20"}, threads: 3, processes: 5, pool: 21},
		"explicit pool": {env: map[string]string{"DB_POOL": "7"}, threads: 6, processes: 3, pool: 7},
	} {
		dir := t.TempDir()
		for f, body := range c.files {
			os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o700)
			os.WriteFile(filepath.Join(dir, f), []byte(body), 0o600)
		}
		got, err := concurrency(env(c.env), dir, 6)
		if err != nil || got.JobThreads != c.threads || got.JobProcesses != c.processes || got.DBPool != c.pool {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}
