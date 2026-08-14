// Inbound adapter: translates HTTP into domain calls and back.
package http

import (
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"

	"github.com/kevincalle/itsg-challenge/go-api/internal/auth"
	"github.com/kevincalle/itsg-challenge/go-api/internal/stats"
)

type RouterConfig struct {
	Logger       *slog.Logger
	Verifier     *auth.Verifier
	Issuer       *auth.Issuer
	Credentials  auth.CredentialStore
	Factorizer   Factorizer
	Rotator      Rotator
	Statistics   StatisticsService
	MaxDimension int
	Version      string
	AllowOrigins string
}

type StatisticsService interface {
	stats.Calculator
	DependencyChecker
}

func NewRouter(cfg RouterConfig) *fiber.App {
	app := fiber.New(fiber.Config{
		ErrorHandler: ErrorHandler,
		BodyLimit:    4 * 1024 * 1024,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		DisableStartupMessage: true,
		ServerHeader:          "",
		AppName: "itsg-go-api",
	})

	// Middleware order: RequestID → Recover → RequestLogger → CORS
	app.Use(RequestID(cfg.Logger))
	app.Use(Recover())
	app.Use(RequestLogger())

	app.Use(cors.New(cors.Config{
		AllowOrigins: cfg.AllowOrigins,
		AllowMethods: "GET,POST,OPTIONS",
		AllowHeaders: "Content-Type,Authorization,X-Request-ID",
		ExposeHeaders: "X-Request-ID",
		MaxAge:        3600,
	}))

	healthHandler := NewHealthHandler(cfg.Statistics, cfg.Version)
	authHandler := NewAuthHandler(cfg.Credentials, cfg.Issuer)
	matrixHandler := NewMatrixHandler(cfg.Factorizer, cfg.Statistics, cfg.MaxDimension)
	rotationHandler := NewRotationHandler(cfg.Rotator, cfg.MaxDimension)
	processHandler := NewProcessHandler(cfg.Factorizer, cfg.Rotator, cfg.Statistics, cfg.MaxDimension)

	// Public routes (unauthenticated)
	app.Get("/health/live", healthHandler.Live)
	app.Get("/health/ready", healthHandler.Ready)

	v1 := app.Group("/api/v1")
	v1.Post("/auth/login", authHandler.Login)

	// Protected routes (require valid JWT)
	protected := v1.Group("", Authenticate(cfg.Verifier))
	protected.Post("/matrix/factorize", matrixHandler.Factorize)
	protected.Post("/matrix/rotate", rotationHandler.Rotate)
	protected.Post("/matrix/process", processHandler.Process)

	return app
}
