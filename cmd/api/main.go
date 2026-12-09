// Command api menjalankan server HTTP helpdesk.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"helpdesk-api/internal/config"
	"helpdesk-api/internal/db"
	"helpdesk-api/internal/server"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gagal:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("konfigurasi:\n%w", err)
	}

	var handler slog.Handler = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug})
	if cfg.IsProduction() {
		handler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	}
	log := slog.New(handler)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	app := server.New(server.Deps{DB: pool, Log: log, WebOrigin: cfg.WebOrigin, Version: version})

	errCh := make(chan error, 1)
	go func() {
		log.Info("helpdesk-api berjalan", "port", cfg.Port, "env", cfg.AppEnv, "email_driver", cfg.EmailDriver)
		errCh <- app.Listen(fmt.Sprintf(":%d", cfg.Port))
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("menghentikan server…")
		return app.ShutdownWithTimeout(10 * time.Second)
	}
}
