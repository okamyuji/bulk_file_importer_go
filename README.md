# bulk_file_importer_go

## 概要

CSVと画像、動画をまとめて取り込むWebアプリケーションです。Railsで書かれた[bulk_file_importer](https://github.com/okamyuji/bulk_file_importer)と同じ動作をするようにGoで書きました。

サーバーは受け取ったCSVを2000行または8MBごとに、画像と動画を8MBごとに分けてS3へ保存します。引用符で囲んだ改行入りの列は、16MBに達したときと255回を超えて改行したときを除いて、途中で区切りません。ワーカーは分けたデータを並行して処理し、CSVの行はMySQLに書き込み、画像と動画はS3の中で1つのファイルに戻します。処理の一部が失敗したときはその部分だけをやり直せるため、全体を送り直す必要はありません。

取り込める画像と動画は`image/jpeg`、`image/png`、`image/webp`、`video/mp4`、`video/quicktime`です。

1つのCSVにすべての項目が同じ行が複数ある場合は、1件にまとめて保存します。`processed_rows`はまとめる前の行数です。同じ内容の取引を別々に残すときは売上の`memo`か仕訳の`description`に伝票番号などを入れて区別してください。

## Railsアプリとの互換性

次の項目は元のRailsアプリと同じ結果になります。

- HTTPの応答（状態コード、ヘッダー、本文）
- `/cable`の通知
- MySQLのテーブルに残る値
- S3のキー、内容、メタデータ
- `AUDIT`で始まる監査ログ
- ジョブの再試行の回数と間隔

ジョブは[Solid Queue](https://github.com/rails/solid_queue)と同じテーブルに積みます。Railsアプリが積んだジョブをこのアプリのワーカーで処理でき、逆の組み合わせにも対応しています。

既存の設定をそのまま使えるように、環境変数の名前も`RAILS_ENV`などを含めて元のアプリに合わせました。

## 必要なもの

- Go 1.27以降
- Node.js 22以降とpnpm
- MySQL 8.0以降
- Docker（S3互換ストレージの[Floci](https://github.com/floci-io/floci)を動かします）

## 使い始める

MySQLを`127.0.0.1:3306`で動かしてから次のコマンドを実行してください。1行目は`docker-compose.yml`が使うDockerネットワークを作るコマンドなので、作成済みなら不要です。

```bash
docker network create mysql8_default
make setup
make dev
```

ブラウザで http://localhost:5173 を開くと画面が表示されます。

開発環境で`SECRET_KEY_BASE`を設定していない場合、サーバーは起動のたびに新しい鍵を作ります。再起動のあともログインを保ちたいときは、この変数を設定してください。

## コマンド

実行ファイルは1つで、引数によって役割が変わります。複数の引数を渡すと左から順に実行します。

| 引数 | 役割 |
|---|---|
| `server` | HTTPサーバーを動かします。引数を省略したときの動作です |
| `jobs` | ジョブのワーカーを動かします |
| `db:prepare` | データベースとテーブルを作ります |
| `db:grant_app_user` | アプリ用のMySQLユーザーに、読み書きの権限だけを与えます |
| `file_import:benchmark[行数]` | 合成したCSVを取り込み、かかった時間を表示します |

`make help`を実行すると、開発用のターゲットを一覧で確認できます。

## 環境変数

| 変数 | 既定値 | 用途 |
|---|---|---|
| `RAILS_ENV` | `development` | 動作環境です |
| `PORT` | `3000` | HTTPサーバーのポートです |
| `RAILS_LOG_LEVEL` | `info` | 出力するログの下限です |
| `DB_HOST`、`DB_PORT`、`DB_USERNAME`、`DB_PASSWORD` | `127.0.0.1`、`3306`、`root`、`password` | 開発環境のMySQLです |
| `DATABASE_HOST`、`DATABASE_PORT`、`DATABASE_USERNAME`、`DATABASE_PASSWORD`、`DATABASE_NAME` | なし | 本番のMySQLです |
| `DATABASE_APP_USERNAME`、`DATABASE_APP_PASSWORD` | なし | `db:grant_app_user`が作るユーザーです |
| `AWS_REGION` | `us-east-1` | S3のリージョンです |
| `S3_BUCKET` | `bulk-file-importer-dev` | 保存先のバケットです。本番では必須です |
| `S3_ENDPOINT` | `http://localhost:4566` | S3互換ストレージのURLです。本番では指定したときだけ使います |
| `AWS_ACCESS_KEY_ID`、`AWS_SECRET_ACCESS_KEY` | `test`、`test` | `S3_ENDPOINT`に接続するときの資格情報です。`S3_ENDPOINT`がなければAWSの標準の手順で探し、既定値は使いません |
| `FRONTEND_ORIGIN` | `http://localhost:5173` | CORSで許可するオリジンです。本番では必須です |
| `SECRET_KEY_BASE` | なし | Cookieの暗号化に使う鍵です。本番ではこの変数か`RAILS_MASTER_KEY`が必須です |
| `RAILS_MASTER_KEY` | なし | Railsの資格情報ファイルを復号する鍵です。作業ディレクトリの`config/credentials.yml.enc`か`config/credentials/production.yml.enc`を読みます。使える`secret_key_base`は、Railsが作るような30文字以上の英数字だけです |
| `DEVISE_JWT_SECRET_KEY` | `SECRET_KEY_BASE`の値 | JWTの署名に使う鍵です |
| `JOB_CONCURRENCY`、`JOB_THREADS` | CPUの数から算出 | 2つを掛けた数のジョブを同時に処理します |
| `RAILS_MAX_THREADS`、`DB_POOL` | CPUの数から算出 | MySQLへの接続数の上限を決めます |
| `SOLID_QUEUE_IN_PUMA` | なし | 設定すると、サーバーのプロセスでジョブも処理します |

## テスト

```bash
make test
make e2e
make quality
```

`make test`にはMySQLとS3互換ストレージが必要です。テストは専用のデータベースとバケットを作り、終了時に削除します。接続先を変えるときは`DB_HOST`、`DB_PORT`、`DB_PASSWORD`、`S3_ENDPOINT`を指定してください。

`compat/golden`には元のRailsアプリを動かして記録した結果が入っています。`compat/harness`のテストはこのアプリに同じ操作を行い、記録と1行ずつ比べます。

Railsアプリの動作を変えたときは次のコマンドで記録を更新してください。接続先のデータベースとバケットは空になるので、検証用の環境以外では実行しないでください。

```bash
go run ./compat/harness \
  -base http://127.0.0.1:3000 \
  -db 'root:password@tcp(127.0.0.1:3306)/' \
  -name <検証用のデータベース名> \
  -s3 http://127.0.0.1:4566 \
  -bucket <検証用のバケット名> \
  -out compat/golden/app.golden
```

`compat/golden`のほかのファイルは`compat/oracle`のスクリプトで更新します。実行方法は各スクリプトの先頭にあります。

## 本番用のイメージ

```bash
make build
```

サーバー用の`web`とワーカー用の`worker`の2つのイメージができます。どちらにもシェルと`curl`が入っていないため、コンテナの中で`curl`を使うECSのヘルスチェックは動きません。ロードバランサーから`/up`を確認する設定に変えてください。

イメージには資格情報ファイルを含めていません。`RAILS_MASTER_KEY`を使うときは、元のアプリの`config/credentials.yml.enc`をコンテナの`/app/config/credentials.yml.enc`にマウントしてください。`SECRET_KEY_BASE`を設定する場合、このファイルは不要です。

Railsアプリのデプロイ設定を引き継ぐときは、コンテナのコマンドを次のように置き換えます。

| Railsアプリ | このアプリ |
|---|---|
| `bin/rails server` | `server` |
| `bin/jobs` | `jobs` |
| `ruby bin/rails db:prepare db:grant_app_user` | `db:prepare db:grant_app_user` |

## Railsの部品に代わるコード

元のアプリでRailsやgemが担っていた処理の一部を、このアプリは自前のコードで行います。gemの脆弱性修正は自動では入りません。次のgemに脆弱性情報が出たら、対応するパッケージにも同じ問題がないか確かめてください。

| 元の部品 | 対応するパッケージ |
|---|---|
| Puma、Rack、Action Pack | `internal/web`、`internal/railscookie` |
| Devise、devise-jwt、jwt | `internal/web`、`internal/jwt` |
| Action Cable、Solid Cable | `internal/web`、`internal/cable` |
| Solid Queue | `internal/queue` |
| Active Storage、Marcel | `internal/store`、`internal/jobs`、`internal/marcel` |
| csv | `internal/rcsv` |

大きすぎる要求の扱いは元のアプリと一部で異なります。multipartの本文が上限を超えると、元のアプリは500を返しますが、このアプリは400を返します。JSONの本文は1MBまでしか受け付けません。

## ライセンス

MITライセンスで公開しています。
