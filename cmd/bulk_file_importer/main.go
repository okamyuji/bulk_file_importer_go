// bulk_file_importer CSVと画像、動画を取り込むサーバーとワーカー。
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"syscall"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/cable"
	"github.com/okamyuji/bulk_file_importer_go/internal/config"
	"github.com/okamyuji/bulk_file_importer_go/internal/jobs"
	"github.com/okamyuji/bulk_file_importer_go/internal/queue"
	"github.com/okamyuji/bulk_file_importer_go/internal/storage"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
	"github.com/okamyuji/bulk_file_importer_go/internal/tasks"
	"github.com/okamyuji/bulk_file_importer_go/internal/web"
)

const usage = `usage: bulk_file_importer [command...]

  server                        HTTPサーバーを動かす（既定）
  jobs                          ジョブのワーカーを動かす
  db:prepare                    データベースとテーブルを作る
  db:grant_app_user             DATABASE_APP_USERNAMEに読み書きの権限を与える
  file_import:benchmark[rows]   取り込みの速さを測る
`

var benchmarkCommand = regexp.MustCompile(`^file_import:benchmark(?:\[(.*)\])?$`)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	commands := os.Args[1:]
	if len(commands) == 0 {
		commands = []string{"server"}
	}
	for _, command := range commands {
		if err := run(ctx, command); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

func run(ctx context.Context, command string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	c, err := config.Load(os.LookupEnv, root)
	if err != nil {
		return err
	}
	if command == "db:prepare" {
		return store.Prepare(ctx, c)
	}

	db, err := store.Open(c)
	if err != nil {
		return err
	}
	defer db.Close()
	s3, err := storage.New(ctx, c)
	if err != nil {
		return err
	}
	runner := &jobs.Runner{DB: db, S3: s3, Log: audit.New(os.Stdout, c.LogLevel)}
	worker := &queue.Worker{DB: db.Queue, Threads: c.JobProcesses * c.JobThreads, Handle: runner.Handle, Log: runner.Log, Recurring: c.Production, ShutdownTimeout: 5 * time.Second}

	switch command {
	case "server":
		return serve(ctx, c, runner, worker)
	case "jobs":
		return worker.Run(ctx)
	case "db:grant_app_user":
		return tasks.GrantAppUser(ctx, os.Stdout, c, db.App, os.Getenv("DATABASE_APP_USERNAME"), os.Getenv("DATABASE_APP_PASSWORD"))
	}
	if m := benchmarkCommand.FindStringSubmatch(command); m != nil {
		return tasks.Benchmark(ctx, os.Stdout, c, runner, m[1], os.Getenv("BENCH_MODE") == "legacy")
	}
	return errors.New(usage)
}

func serve(ctx context.Context, c config.Config, runner *jobs.Runner, worker *queue.Worker) error {
	hub := &cable.Hub{DB: runner.DB.Cable, Log: runner.Log}
	go hub.Run(ctx)
	finished := make(chan error, 1)
	if _, ok := os.LookupEnv("SOLID_QUEUE_IN_PUMA"); ok {
		go func() { finished <- worker.Run(ctx) }()
	} else {
		finished <- nil
	}
	err := web.New(c, runner, hub).Serve(ctx, net.JoinHostPort("", c.Port))
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-finished
}
