package config

import (
	"strings"
	"testing"
	"time"
)

// validEnv is the minimum set of variables required for a successful load.
func validEnv() map[string]string {
	return map[string]string{
		"DEMO_PASSWORD_HASH": "$2a$10$abcdefghijklmnopqrstuv",
	}
}

// setEnv applies the given variables via t.Setenv, which restores the previous
// values automatically. Note that t.Setenv makes a test incompatible with
// t.Parallel() - deliberately accepted here, because process-wide environment
// mutation genuinely cannot be parallelised safely.
func setEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for key, value := range env {
		t.Setenv(key, value)
	}
}

func TestLoad_Defaults(t *testing.T) {
	setEnv(t, validEnv())

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Port != 8080 {
		t.Errorf("Port = %d, want 8080", cfg.Port)
	}
	if cfg.Env != "development" {
		t.Errorf("Env = %q, want %q", cfg.Env, "development")
	}
	if cfg.JWTTTL != 15*time.Minute {
		t.Errorf("JWTTTL = %v, want 15m", cfg.JWTTTL)
	}
	if cfg.StatsServiceTimeout != 5*time.Second {
		t.Errorf("StatsServiceTimeout = %v, want 5s", cfg.StatsServiceTimeout)
	}
	if cfg.MaxMatrixDimension != 100 {
		t.Errorf("MaxMatrixDimension = %d, want 100", cfg.MaxMatrixDimension)
	}
	if !cfg.IsDevelopment() {
		t.Error("IsDevelopment() = false, want true for the default env")
	}
}

func TestLoad_ReadsOverrides(t *testing.T) {
	env := validEnv()
	env["APP_ENV"] = "production"
	env["GO_API_PORT"] = "9090"
	env["JWT_TTL"] = "1h30m"
	env["STATS_SERVICE_TIMEOUT"] = "250ms"
	env["MAX_MATRIX_DIMENSION"] = "50"
	env["STATS_SERVICE_URL"] = "https://stats.internal:8443"
	setEnv(t, env)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Port != 9090 {
		t.Errorf("Port = %d, want 9090", cfg.Port)
	}
	if cfg.JWTTTL != 90*time.Minute {
		t.Errorf("JWTTTL = %v, want 1h30m", cfg.JWTTTL)
	}
	if cfg.StatsServiceTimeout != 250*time.Millisecond {
		t.Errorf("StatsServiceTimeout = %v, want 250ms", cfg.StatsServiceTimeout)
	}
	if cfg.IsDevelopment() {
		t.Error("IsDevelopment() = true, want false in production")
	}
}

// TestLoad_MissingPasswordHashFailsFast verifies we refuse to boot without a
// credential hash, rather than starting an API whose login endpoint can never work.
func TestLoad_MissingPasswordHashFailsFast(t *testing.T) {
	// Deliberately do NOT set DEMO_PASSWORD_HASH.
	t.Setenv("APP_ENV", "development")

	_, err := Load()
	if err == nil {
		t.Fatal("expected Load to fail without DEMO_PASSWORD_HASH")
	}
	if !strings.Contains(err.Error(), "DEMO_PASSWORD_HASH") {
		t.Errorf("error should name the missing variable, got: %v", err)
	}
}

func TestLoad_RejectsInvalidValues(t *testing.T) {
	testCases := []struct {
		name        string
		env         map[string]string
		errContains string
	}{
		{"non-numeric port", map[string]string{"GO_API_PORT": "not-a-number"}, "GO_API_PORT"},
		{"port out of range", map[string]string{"GO_API_PORT": "70000"}, "GO_API_PORT"},
		{"zero port", map[string]string{"GO_API_PORT": "0"}, "GO_API_PORT"},
		// A bare number is ambiguous (15 seconds? nanoseconds?) so it must be rejected
		// rather than guessed - especially for a security-relevant token lifetime.
		{"bare number as duration", map[string]string{"JWT_TTL": "15"}, "JWT_TTL"},
		{"negative duration", map[string]string{"JWT_TTL": "-5m"}, "JWT_TTL"},
		{"zero timeout", map[string]string{"STATS_SERVICE_TIMEOUT": "0s"}, "STATS_SERVICE_TIMEOUT"},
		{"invalid max dimension", map[string]string{"MAX_MATRIX_DIMENSION": "0"}, "MAX_MATRIX_DIMENSION"},
		{"stats url without a scheme", map[string]string{"STATS_SERVICE_URL": "stats.internal:3000"}, "STATS_SERVICE_URL"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			env := validEnv()
			for k, v := range tc.env {
				env[k] = v
			}
			setEnv(t, env)

			_, err := Load()
			if err == nil {
				t.Fatalf("expected Load to fail for %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.errContains) {
				t.Errorf("error should mention %q, got: %v", tc.errContains, err)
			}
		})
	}
}

// TestLoad_ReportsAllProblemsAtOnce verifies configuration errors accumulate.
// Someone bootstrapping the service should learn about all four variables they got
// wrong in one run, not across four restarts.
func TestLoad_ReportsAllProblemsAtOnce(t *testing.T) {
	setEnv(t, map[string]string{
		"GO_API_PORT":           "-1",
		"JWT_TTL":               "not-a-duration",
		"MAX_MATRIX_DIMENSION":  "-5",
		"STATS_SERVICE_TIMEOUT": "also-not-a-duration",
		// DEMO_PASSWORD_HASH deliberately absent.
	})

	_, err := Load()
	if err == nil {
		t.Fatal("expected Load to fail")
	}

	for _, expected := range []string{
		"GO_API_PORT", "JWT_TTL", "MAX_MATRIX_DIMENSION",
		"STATS_SERVICE_TIMEOUT", "DEMO_PASSWORD_HASH",
	} {
		if !strings.Contains(err.Error(), expected) {
			t.Errorf("error should mention %q so all problems are visible at once.\ngot: %v",
				expected, err)
		}
	}
}
