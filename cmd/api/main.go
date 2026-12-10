// Command api menjalankan server HTTP helpdesk.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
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
	"helpdesk-api/internal/jobs"
	"helpdesk-api/internal/mail"
	"helpdesk-api/internal/master"
	"helpdesk-api/internal/notify"
	"helpdesk-api/internal/secretbox"
	"helpdesk-api/internal/server"
	"helpdesk-api/internal/storage"
	"helpdesk-api/internal/sweep"
	"helpdesk-api/internal/telegram"
	"helpdesk-api/internal/ticket"
	"helpdesk-api/internal/webpush"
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
		MagicLink:    cfg.MagicLink,
	}
	if cfg.DevLogin {
		log.Warn("DEV_LOGIN aktif: /auth/dev/login bisa masuk tanpa Google. Jangan dipakai di server sungguhan.")
	}
	if !authHandler.Provider.Configured() {
		log.Warn("GOOGLE_CLIENT_ID/SECRET kosong: tombol Masuk dengan Google belum berfungsi")
	}

	files := storage.Disk{Dir: cfg.StorageDir}
	maxFile := int64(cfg.MaxUploadMB) << 20
	secrets, err := secretbox.New(cfg.EncryptionKey)
	if err != nil {
		return err
	}
	if secrets == nil {
		log.Warn("ENCRYPTION_KEY kosong: kolom rahasia tiket tidak bisa dipakai")
	}
	ticketHandler := &ticket.Handler{
		Store:          ticket.PgStore{DB: pool, Files: files, MaxFileBytes: maxFile},
		Ext:            ticket.PgStore{DB: pool, Files: files, MaxFileBytes: maxFile, Secrets: secrets},
		RequireSession: authHandler.RequireSession,
		Session:        auth.Current,
		Signer:         ticket.Signer{Key: signingKey(cfg.EncryptionKey, log), BaseURL: cfg.PublicURL, TTL: time.Hour},
		Files:          files,
	}
	notifyStore := notify.Store{DB: pool}
	ticketHandler.OnView = func(ctx context.Context, userID, ticketNo string) {
		if err := notifyStore.MarkTicketRead(ctx, userID, ticketNo); err != nil {
			log.Warn("notifikasi: gagal menandai dibaca", "err", err)
		}
	}
	hub := notify.NewHub()
	notifyHandler := &notify.Handler{Store: notifyStore, Hub: hub, RequireSession: authHandler.RequireSession, Session: auth.Current,
		SessionValid: func(ctx context.Context, token string) bool {
			su, err := authHandler.Service.Store.SessionByToken(ctx, auth.HashToken(token))
			return err != nil || su != nil // error database sesaat: jangan putuskan stream
		}}
	masterHandler := &master.Handler{Store: master.PgStore{DB: pool}, SLA: master.PgStore{DB: pool}, Contracts: master.PgStore{DB: pool}, Settings: master.PgStore{DB: pool}, Announcements: master.PgStore{DB: pool}, Labels: master.PgStore{DB: pool}, Fields: master.PgStore{DB: pool}, RequireSession: authHandler.RequireSession, Session: auth.Current}

	portalHandler := &master.PortalHandler{Store: master.PgStore{DB: pool}, RequireSession: authHandler.RequireSession, Session: auth.Current}
	vapid, err := webpush.New(cfg.VAPIDPublicKey, cfg.VAPIDPrivateKey, cfg.VAPIDSubject)
	if err != nil {
		return err
	}
	bot := telegram.New(cfg.TelegramBotToken)
	accountHandler := &account.Handler{DB: pool, RequireSession: authHandler.RequireSession, Session: auth.Current,
		Push: vapid, Telegram: bot}

	app := server.New(server.Deps{DB: pool, Log: log, WebOrigin: cfg.WebOrigin, Version: version,
		BodyLimit: int(maxFile)*ticket.MaxFilesPerSend + 1<<20,
		Modules:   []server.Module{authHandler, ticketHandler, masterHandler, portalHandler, accountHandler, notifyHandler}})

	// Antrean kerja latar: email undangan, magic link, dan notifikasi tiket.
	var mailer mail.Mailer = mail.LogMailer{Log: log}
	if cfg.EmailDriver == "smtp" {
		mailer = mail.SMTPMailer{Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Pass: cfg.SMTPPass,
			From: cfg.EmailFrom, FromName: mail.AppName}
	}
	handlers := auth.EmailJobs(mailer, cfg.WebOrigin)
	handlers[notify.JobEmail] = notify.EmailJob(pool, mailer, cfg.WebOrigin)
	handlers[notify.JobNotice] = notify.NoticeJob(pool, mailer, cfg.WebOrigin)
	handlers[notify.JobDigest] = notify.DigestJob(pool, mailer, cfg.WebOrigin)
	handlers[notify.JobPush] = notify.PushJob(pool, vapid)
	handlers[notify.JobTelegram] = notify.TelegramJob(pool, bot, cfg.WebOrigin)
	worker := &jobs.Worker{DB: pool, Log: log, Handlers: handlers,
		Secret: map[string]bool{auth.JobInvitationEmail: true, auth.JobMagicLinkEmail: true}}
	workerDone := make(chan struct{})
	go func() { worker.Run(ctx); close(workerDone) }()
	go hub.Listen(ctx, pool, log)
	// Pemeriksaan berkala: pengingat kontrak, SLA, dan aturan otomatis.
	sweeper := &sweep.Runner{DB: pool, Log: log, Tasks: sweep.Default()}
	go sweeper.Run(ctx)
	defer func() { stop(); <-workerDone; <-hub.Done() }()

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

// signingKey: kunci tanda tangan URL lampiran, diturunkan dari ENCRYPTION_KEY supaya tetap sama setelah restart.
// Bila kosong (lokal), kunci acak per proses: URL lampiran lama berhenti berlaku saat API dijalankan ulang.
func signingKey(encKey string, log *slog.Logger) []byte {
	if encKey != "" {
		m := hmac.New(sha256.New, []byte(encKey))
		m.Write([]byte("attachment-url-signing"))
		return m.Sum(nil)
	}
	log.Warn("ENCRYPTION_KEY kosong: kunci URL lampiran dibuat acak dan berubah setiap API dijalankan ulang")
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return k
}
