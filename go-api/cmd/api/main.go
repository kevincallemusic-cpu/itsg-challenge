// Entry point for the Go gateway service.
// Composition root: wires all dependencies explicitly (no framework, no container).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kevincalle/itsg-challenge/go-api/internal/auth"
	"github.com/kevincalle/itsg-challenge/go-api/internal/config"
	apphttp "github.com/kevincalle/itsg-challenge/go-api/internal/http"
	"github.com/kevincalle/itsg-challenge/go-api/internal/logging"
	"github.com/kevincalle/itsg-challenge/go-api/internal/qr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/rotation"
	"github.com/kevincalle/itsg-challenge/go-api/internal/stats"
)

// Overridden at build time: go build -ldflags "-X main.version=$(git rev-parse --short HEAD)"
var version = "dev"

// Bounds how long we wait for in-flight requests during shutdown.
const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := logging.New(cfg.Env, cfg.LogLevel)
	slog.SetDefault(logger)

	logger.Info("starting go-api",
		"version", version,
		"env", cfg.Env,
		"port", cfg.Port,
		"stats_service_url", cfg.StatsServiceURL,
		"max_matrix_dimension", cfg.MaxMatrixDimension,
	)

	issuer, err := auth.NewIssuer(cfg.JWTPrivateKeyPath, cfg.JWTIssuer, cfg.JWTAudience, cfg.JWTTTL)
	if err != nil {
		return fmt.Errorf("initialising jwt issuer: %w", err)
	}

	verifier := auth.NewVerifier(issuer.PublicKey(), cfg.JWTIssuer, cfg.JWTAudience)
	credentials := auth.NewDemoCredentialStore(cfg.DemoUsername, cfg.DemoPasswordHash)

	factorizer := qr.NewService()
	rotator := rotation.NewService()
	statistics := stats.NewHTTPClient(cfg.StatsServiceURL, cfg.StatsServiceTimeout)

	app := apphttp.NewRouter(apphttp.RouterConfig{
		Logger:       logger,
		Verifier:     verifier,
		Issuer:       issuer,
		Credentials:  credentials,
		Factorizer:   factorizer,
		Rotator:      rotator,
		Statistics:   statistics,
		MaxDimension: cfg.MaxMatrixDimension,
		Version:      version,
		AllowOrigins: allowedOrigins(cfg),
	})

	serverErrors := make(chan error, 1)
	go func() {
		addr := fmt.Sprintf(":%d", cfg.Port)
		logger.Info("http server listening", "addr", addr)
		serverErrors <- app.Listen(addr)
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-serverErrors:
		if err != nil {
			return fmt.Errorf("http server failed: %w", err)
		}
		return nil

	case <-ctx.Done():
		logger.Info("shutdown signal received; draining connections",
			"timeout", shutdownTimeout.String())

		if err := app.ShutdownWithTimeout(shutdownTimeout); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				logger.Warn("graceful shutdown timed out; some requests were terminated")
				return nil
			}
			return fmt.Errorf("graceful shutdown failed: %w", err)
		}

		logger.Info("shutdown complete")
		return nil
	}
}

func allowedOrigins(cfg config.Config) string {
	if origins := os.Getenv("CORS_ALLOW_ORIGINS"); origins != "" {
		return origins
	}
	if cfg.IsDevelopment() {
		return "http://localhost:5173,http://localhost:4173,http://localhost:3001"
	}
	return ""
}
