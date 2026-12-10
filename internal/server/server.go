// Package server merakit aplikasi HTTP (Fiber): middleware, penanganan error, dan rute.
package server

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/gofiber/fiber/v2/middleware/requestid"
	"helpdesk-api/internal/i18n"
)

// Pinger dipenuhi *pgxpool.Pool; dipisah supaya rute health bisa dites tanpa database.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Module adalah sekumpulan rute yang dipasang ke aplikasi (auth, tiket, ...).
type Module interface {
	Mount(app *fiber.App)
}

type Deps struct {
	DB        Pinger
	Log       *slog.Logger
	WebOrigin string
	Version   string
	Modules   []Module
	// BodyLimit: ukuran maksimal satu request (byte). 0 = 25 MB.
	BodyLimit int
}

// ErrorBody adalah bentuk standar respons error API.
type ErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func New(d Deps) *fiber.App {
	app := fiber.New(fiber.Config{
		AppName:               "helpdesk-api",
		DisableStartupMessage: true,
		BodyLimit:             bodyLimit(d.BodyLimit),
		ErrorHandler:          errorHandler(d.Log),
	})

	app.Use(recover.New())
	app.Use(requestid.New())
	app.Use(requestLogger(d.Log))
	app.Use(cors.New(cors.Config{
		// Widget publik (/widget/v1) punya CORS sendiri per kunci (allowed_origins); webhook (/webhooks/) dipanggil
		// server ke server (GitHub), bukan browser, jadi tidak butuh CORS.
		Next: func(c *fiber.Ctx) bool {
			return strings.HasPrefix(c.Path(), "/widget/") || strings.HasPrefix(c.Path(), "/webhooks/")
		},
		AllowOrigins:     d.WebOrigin,
		AllowCredentials: true,
		AllowHeaders:     "Content-Type, X-Request-ID",
		AllowMethods:     "GET,POST,PUT,PATCH,DELETE,OPTIONS",
	}))

	app.Get("/health", health(d))
	for _, m := range d.Modules {
		m.Mount(app)
	}

	app.Use(func(c *fiber.Ctx) error {
		return fiber.NewError(fiber.StatusNotFound, "Alamat tidak ditemukan")
	})
	return app
}

func bodyLimit(n int) int {
	if n <= 0 {
		return 25 * 1024 * 1024
	}
	return n
}

func health(d Deps) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.UserContext(), 2*time.Second)
		defer cancel()
		dbStatus := "ok"
		status := fiber.StatusOK
		if err := d.DB.Ping(ctx); err != nil {
			d.Log.Warn("health: database tidak merespons", "err", err)
			dbStatus = "down"
			status = fiber.StatusServiceUnavailable
		}
		return c.Status(status).JSON(fiber.Map{
			"status":   map[bool]string{true: "ok", false: "degraded"}[status == fiber.StatusOK],
			"database": dbStatus,
			"version":  d.Version,
		})
	}
}

func errorHandler(log *slog.Logger) fiber.ErrorHandler {
	return func(c *fiber.Ctx, err error) error {
		code := fiber.StatusInternalServerError
		msg := "Terjadi kesalahan di server"
		var fe *fiber.Error
		if errors.As(err, &fe) {
			code = fe.Code
			msg = fe.Message
		} else {
			log.Error("unhandled error", "err", err, "path", c.Path(), "request_id", c.Locals("requestid"))
		}
		var body ErrorBody
		body.Error.Code = codeName(code)
		body.Error.Message = i18n.T(i18n.FromCtx(c), msg)
		return c.Status(code).JSON(body)
	}
}

func codeName(status int) string {
	switch status {
	case fiber.StatusBadRequest:
		return "bad_request"
	case fiber.StatusUnauthorized:
		return "unauthorized"
	case fiber.StatusForbidden:
		return "forbidden"
	case fiber.StatusNotFound:
		return "not_found"
	case fiber.StatusConflict:
		return "conflict"
	case fiber.StatusUnprocessableEntity:
		return "validation_failed"
	case fiber.StatusTooManyRequests:
		return "rate_limited"
	default:
		if status >= 500 {
			return "internal"
		}
		return "error"
	}
}

func requestLogger(log *slog.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		start := time.Now()
		err := c.Next()
		status := c.Response().StatusCode()
		if err != nil {
			var fe *fiber.Error
			if errors.As(err, &fe) {
				status = fe.Code
			} else {
				status = fiber.StatusInternalServerError
			}
		}
		level := slog.LevelInfo
		if status >= 500 {
			level = slog.LevelError
		}
		log.Log(c.UserContext(), level, "request",
			"method", c.Method(),
			"path", c.Path(),
			"status", status,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", c.Locals("requestid"),
		)
		return err
	}
}
