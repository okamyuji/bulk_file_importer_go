.DEFAULT_GOAL := help
APP := ./cmd/bulk_file_importer
DB_HOST ?= 127.0.0.1
DB_PORT ?= 3306
DB_PASSWORD ?= password
S3_ENDPOINT ?= http://127.0.0.1:4566
export DB_HOST DB_PORT DB_PASSWORD S3_ENDPOINT

.PHONY: help setup dev test e2e quality format up down migrate build clean

help: ## ターゲットの一覧を表示する
	@grep -hE '^[a-z0-9]+:.*## ' $(MAKEFILE_LIST) | awk -F ':.*## ' '{printf "%-10s %s\n", $$1, $$2}'

setup: up ## 依存の取得とデータベースの作成
	go mod download
	pnpm --dir frontend install --frozen-lockfile
	$(MAKE) migrate

dev: ## サーバー、ワーカー、Viteを起動する
	go build -o bin/bulk_file_importer $(APP)
	@trap 'kill 0' EXIT; bin/bulk_file_importer server & bin/bulk_file_importer jobs & pnpm --dir frontend dev --port 5173 & wait

test: ## Goのテストを実行する（MySQLとS3互換ストレージが必要）
	TEST_DB_ADDR=$(DB_HOST):$(DB_PORT) TEST_DB_PASSWORD=$(DB_PASSWORD) TEST_S3_ENDPOINT=$(S3_ENDPOINT) go test -race -coverpkg=./internal/... -coverprofile=coverage.out ./...
	@go tool cover -func=coverage.out | tail -1

e2e: ## PlaywrightのE2Eテストを実行する
	pnpm --dir frontend e2e

quality: ## 整形、静的解析、型検査、テストをまとめて実行する
	@test -z "$$(gofmt -l cmd internal compat)" || { gofmt -l cmd internal compat; exit 1; }
	go vet ./...
	pnpm --dir frontend lint
	pnpm --dir frontend typecheck
	pnpm --dir frontend format:check
	pnpm --dir frontend stylelint
	$(MAKE) test

format: ## GoとTypeScriptを整形する
	gofmt -w cmd internal compat
	pnpm --dir frontend format

up: ## S3互換ストレージを起動する
	docker compose up -d

down: ## S3互換ストレージを停止する
	docker compose down

migrate: ## データベースとテーブルを作る
	go run $(APP) db:prepare

build: ## 本番用のイメージ（webとworker）を作る
	docker build --target web -t bulk-file-importer-go:web .
	docker build --target worker -t bulk-file-importer-go:worker .

clean: ## 生成物を消す
	rm -rf bin coverage.out frontend/dist frontend/test-results frontend/playwright-report
