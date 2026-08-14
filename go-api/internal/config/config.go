// Package config loads runtime config from environment exactly once at startup.
// A missing variable is a startup crash, not a runtime surprise.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Env      string
	LogLevel string
	Port     int

	JWTPrivateKeyPath string
	JWTIssuer         string
	JWTAudience       string
	JWTTTL            time.Duration

	DemoUsername     string
	DemoPasswordHash string

	MaxMatrixDimension int

	StatsServiceURL     string
	StatsServiceTimeout time.Duration
}

func (c Config) IsDevelopment() bool { return c.Env == "development" }

// Accumulates all problems before returning (not first-fail).
func Load() (Config, error) {
	var problems []string

	cfg := Config{
		Env:               getString("APP_ENV", "development"),
		LogLevel:          getString("LOG_LEVEL", "info"),
		JWTPrivateKeyPath: getString("JWT_PRIVATE_KEY_PATH", "./keys/jwt_private.pem"),
		JWTIssuer:         getString("JWT_ISSUER", "itsg-go-api"),
		JWTAudience:       getString("JWT_AUDIENCE", "itsg-clients"),
		DemoUsername:      getString("DEMO_USERNAME", "demo"),
		DemoPasswordHash:  getString("DEMO_PASSWORD_HASH", ""),
		StatsServiceURL:   getString("STATS_SERVICE_URL", "http://localhost:3000"),
	}

	var err error

	if cfg.Port, err = getInt("GO_API_PORT", 8080); err != nil {
		problems = append(problems, err.Error())
	}
	if cfg.MaxMatrixDimension, err = getInt("MAX_MATRIX_DIMENSION", 100); err != nil {
		problems = append(problems, err.Error())
	}
	if cfg.JWTTTL, err = getDuration("JWT_TTL", 15*time.Minute); err != nil {
		problems = append(problems, err.Error())
	}
	if cfg.StatsServiceTimeout, err = getDuration("STATS_SERVICE_TIMEOUT", 5*time.Second); err != nil {
		problems = append(problems, err.Error())
	}

	// --- Semantic validation -------------------------------------------------
	// Type-correct but nonsensical values are just as fatal as missing ones.

	if cfg.Port < 1 || cfg.Port > 65535 {
		problems = append(problems, fmt.Sprintf("GO_API_PORT must be between 1 and 65535, got %d", cfg.Port))
	}
	if cfg.MaxMatrixDimension < 1 {
		problems = append(problems, fmt.Sprintf("MAX_MATRIX_DIMENSION must be >= 1, got %d", cfg.MaxMatrixDimension))
	}
	if cfg.JWTTTL <= 0 {
		problems = append(problems, fmt.Sprintf("JWT_TTL must be positive, got %s", cfg.JWTTTL))
	}
	if cfg.StatsServiceTimeout <= 0 {
		problems = append(problems, fmt.Sprintf("STATS_SERVICE_TIMEOUT must be positive, got %s", cfg.StatsServiceTimeout))
	}

	// The service cannot authenticate anyone without a password hash, so refusing
	// to start is strictly safer than booting an API whose login endpoint rejects
	// every request (or worse, accepts an empty password).
	if cfg.DemoPasswordHash == "" {
		problems = append(problems, "DEMO_PASSWORD_HASH is required (generate with: go run ./cmd/genkeys -password <password>)")
	}
	if !strings.HasPrefix(cfg.StatsServiceURL, "http://") && !strings.HasPrefix(cfg.StatsServiceURL, "https://") {
		problems = append(problems, fmt.Sprintf("STATS_SERVICE_URL must start with http:// or https://, got %q", cfg.StatsServiceURL))
	}

	if len(problems) > 0 {
		return Config{}, fmt.Errorf("invalid configuration:\n  - %s", strings.Join(problems, "\n  - "))
	}

	return cfg, nil
}

func getString(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func getInt(key string, fallback int) (int, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer, got %q", key, raw)
	}
	return v, nil
}

// getDuration parses Go duration strings ("15m", "5s", "1h30m").
//
// A bare number is rejected rather than assumed to be seconds or nanoseconds:
// `JWT_TTL=15` is ambiguous, and guessing wrong means a token that lives for 15
// nanoseconds or 15 hours. Ambiguity in a security-relevant setting deserves an
// error, not a default.
func getDuration(key string, fallback time.Duration) (time.Duration, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || raw == "" {
		return fallback, nil
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration such as \"15m\" or \"5s\", got %q", key, raw)
	}
	return v, nil
}

// ErrMissingPrivateKey is returned when the JWT signing key cannot be found.
var ErrMissingPrivateKey = errors.New("jwt private key not found")
