// Package config 移植元と同じ環境変数から設定を読む。
package config

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
)

// Config 起動時に決まる設定。
type Config struct {
	Env        string
	Production bool
	Port       string
	PublicDir  string
	LogLevel   string

	DatabaseName, DBAddr, DBUser, DBPassword string

	S3Region, S3Bucket, S3Endpoint string
	// StorageService active_storage_blobsに記録する保存先の名前。
	StorageService string

	FrontendOrigins          []string
	SecretKeyBase, JWTSecret string

	Concurrency
}

// Lookup os.LookupEnvと同じ形の環境変数の読み取り。
type Lookup func(string) (string, bool)

func (l Lookup) or(fallback string, keys ...string) string {
	for _, k := range keys {
		if v, ok := l(k); ok {
			return v
		}
	}
	return fallback
}

// Load 環境変数とrootの下の資格情報ファイルから設定を組み立てる。
func Load(lookup Lookup, root string) (Config, error) {
	name := cmp.Or(lookup.or("", "RAILS_ENV"), "development")
	c := Config{
		Env: name, Production: name == "production",
		Port:            lookup.or("3000", "PORT"),
		PublicDir:       filepath.Join(root, "public"),
		LogLevel:        lookup.or("info", "RAILS_LOG_LEVEL"),
		S3Region:        lookup.or("us-east-1", "AWS_REGION"),
		S3Bucket:        lookup.or("bulk-file-importer-dev", "S3_BUCKET"),
		S3Endpoint:      lookup.or("", "S3_ENDPOINT"),
		StorageService:  "amazon",
		FrontendOrigins: strings.Split(lookup.or("http://localhost:5173", "FRONTEND_ORIGIN"), ","),
	}
	var host, port string
	if c.Production {
		if err := requireProduction(lookup); err != nil {
			return Config{}, err
		}
		c.DatabaseName = lookup.or("bulk_file_importer", "DATABASE_NAME")
		c.DBUser = lookup.or("admin", "DATABASE_USERNAME", "DB_USERNAME")
		c.DBPassword = lookup.or("", "DATABASE_PASSWORD", "DB_PASSWORD")
		host, port = lookup.or("127.0.0.1", "DATABASE_HOST", "DB_HOST"), lookup.or("3306", "DATABASE_PORT", "DB_PORT")
	} else {
		c.DatabaseName = "bulk_file_importer_" + name
		c.DBUser, c.DBPassword = lookup.or("root", "DB_USERNAME"), lookup.or("password", "DB_PASSWORD")
		host, port = lookup.or("127.0.0.1", "DB_HOST"), lookup.or("3306", "DB_PORT")
		c.S3Endpoint = cmp.Or(c.S3Endpoint, "http://localhost:4566")
		c.StorageService = "amazon_minio"
	}
	c.DBAddr = net.JoinHostPort(host, port)

	var err error
	if c.SecretKeyBase, err = secretKeyBase(lookup, root, name); err != nil {
		return Config{}, err
	}
	if c.SecretKeyBase == "" {
		if c.Production {
			if lookup.or("", "RAILS_MASTER_KEY") != "" {
				return Config{}, errors.New("RAILS_MASTER_KEYで復号するsecret_key_baseがありません。config/credentials.yml.encを置くか、SECRET_KEY_BASEを設定してください")
			}
			return Config{}, errors.New("SECRET_KEY_BASEまたはRAILS_MASTER_KEY未設定")
		}
		c.SecretKeyBase = rand.Text()
	}
	// 空の鍵で署名を検証すると、誰でも有効なトークンを作れる。
	c.JWTSecret = cmp.Or(lookup.or("", "DEVISE_JWT_SECRET_KEY"), c.SecretKeyBase)
	c.Concurrency, err = concurrency(lookup, "/sys/fs/cgroup", runtime.NumCPU())
	return c, err
}

func requireProduction(lookup Lookup) error {
	var missing []string
	for _, k := range []string{"S3_BUCKET", "FRONTEND_ORIGIN"} {
		if rubycompat.Blank(lookup.or("", k)) {
			missing = append(missing, k)
		}
	}
	if missing != nil {
		return errors.New(strings.Join(missing, ", ") + "未設定")
	}
	return nil
}

func secretKeyBase(lookup Lookup, root, env string) (string, error) {
	if v := lookup.or("", "SECRET_KEY_BASE"); v != "" {
		return v, nil
	}
	key := lookup.or("", "RAILS_MASTER_KEY")
	if key == "" {
		return "", nil
	}
	for _, name := range []string{"credentials/" + env + ".yml.enc", "credentials.yml.enc"} {
		path := filepath.Join(root, "config", name)
		body, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		v, err := readCredentials(string(body), key)
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		return v, nil
	}
	return "", nil
}
