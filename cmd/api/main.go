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

	"helpdesk-api/internal/account"
	"helpdesk-api/internal/auth"
	"helpdesk-api/internal/config"
	"helpdesk-api/internal/db"
	"helpdesk-api/internal/master"
	"helpdesk-api/internal/server"
	"helpdesk-api/internal/ticket"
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

	authHandler := &auth.Handler{
		Service:      &auth.Service{Store: auth.PgStore{DB: pool}, SessionTTL: cfg.SessionTTL},
		Provider:     &auth.GoogleProvider{ClientID: cfg.GoogleClientID, ClientSecret: cfg.GoogleClientSecret, RedirectURL: cfg.GoogleRedirectURL},
		Log:          log,
		WebOrigin:    cfg.WebOrigin,
		CookieDomain: cfg.CookieDomain,
		CookieSecure: cfg.IsProduction(),
		DevLogin:     cfg.DevLogin,
	}
	if cfg.DevLogin {
		log.Warn("DEV_LOGIN aktif: /auth/dev/login bisa masuk tanpa Google. Jangan dipakai di server sungguhan.")
	}
	if !authHandler.Provider.Configured() {
		log.Warn("GOOGLE_CLIENT_ID/SECRET kosong: tombol Masuk dengan Google belum berfungsi")
	}

	ticketHandler := &ticket.Handler{Store: ticket.PgStore{DB: pool}, RequireSession: authHandler.RequireSession, Session: auth.Current}
	masterHandler := &master.Handler{Store: master.PgStore{DB: pool}, RequireSession: authHandler.RequireSession, Session: auth.Current}

	portalHandler := &master.PortalHandler{Store: master.PgStore{DB: pool}, RequireSession: authHandler.RequireSession, Session: auth.Current}
	accountHandler := &account.Handler{DB: pool, RequireSession: authHandler.RequireSession, Session: auth.Current}

	app := server.New(server.Deps{DB: pool, Log: log, WebOrigin: cfg.WebOrigin, Version: version,
		Modules: []server.Module{authHandler, ticketHandler, masterHandler, portalHandler, accountHandler}})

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
