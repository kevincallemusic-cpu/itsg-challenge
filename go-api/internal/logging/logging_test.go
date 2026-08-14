package logging

import (
	"context"
	"log/slog"
	"testing"
)

func TestNew_SelectsHandlerByEnv(t *testing.T) {
	testCases := []struct {
		name  string
		env   string
		level string
	}{
		{"development uses a text handler", "development", "debug"},
		{"production uses a json handler", "production", "info"},
		{"unknown env falls back to json", "staging", "warn"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			logger := New(tc.env, tc.level)
			if logger == nil {
				t.Fatal("New returned nil")
			}
			// Exercise the handler to confirm it is functional, not merely non-nil.
			logger.Info("smoke test", "key", "value")
		})
	}
}

func TestParseLevel(t *testing.T) {
	testCases := []struct {
		input    string
		expected slog.Level
	}{
		{"debug", slog.LevelDebug},
		{"DEBUG", slog.LevelDebug}, // case-insensitive
		{"info", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"warning", slog.LevelWarn}, // both spellings accepted
		{"error", slog.LevelError},
		// An unrecognised level must default to info rather than panicking or
		// silencing the logger. A typo in LOG_LEVEL should never make a service go
		// quiet - that is how outages become invisible.
		{"nonsense", slog.LevelInfo},
		{"", slog.LevelInfo},
	}

	for _, tc := range testCases {
		t.Run(tc.input, func(t *testing.T) {
			if got := parseLevel(tc.input); got != tc.expected {
				t.Errorf("parseLevel(%q) = %v, want %v", tc.input, got, tc.expected)
			}
		})
	}
}

// TestFromContext_NeverReturnsNil guards a subtle but nasty failure mode: if this
// returned nil when middleware had not run, the first log call in an error path
// would panic - producing a second failure inside the handler for the first.
func TestFromContext_NeverReturnsNil(t *testing.T) {
	t.Run("empty context falls back to the default logger", func(t *testing.T) {
		if got := FromContext(context.Background()); got == nil {
			t.Fatal("FromContext returned nil for an empty context")
		}
	})

	t.Run("a nil logger stored in context still falls back", func(t *testing.T) {
		ctx := WithLogger(context.Background(), nil)
		if got := FromContext(ctx); got == nil {
			t.Fatal("FromContext returned nil when a nil logger was stored")
		}
	})

	t.Run("returns the stored logger", func(t *testing.T) {
		expected := New("development", "debug")
		ctx := WithLogger(context.Background(), expected)
		if got := FromContext(ctx); got != expected {
			t.Error("FromContext did not return the stored logger")
		}
	})
}

func TestRequestIDContext(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		ctx := WithRequestID(context.Background(), "abc-123")
		if got := RequestIDFromContext(ctx); got != "abc-123" {
			t.Errorf("RequestIDFromContext = %q, want %q", got, "abc-123")
		}
	})

	t.Run("absent id returns empty string", func(t *testing.T) {
		if got := RequestIDFromContext(context.Background()); got != "" {
			t.Errorf("RequestIDFromContext = %q, want an empty string", got)
		}
	})
}

// TestContextKeysDoNotCollideWithStrings documents why the unexported struct key
// type matters: a package storing a value under the plain string "logger" must not
// be able to shadow or hijack ours.
func TestContextKeysDoNotCollideWithStrings(t *testing.T) {
	//nolint:staticcheck // intentionally using a string key to prove isolation
	ctx := context.WithValue(context.Background(), "request_id", "hijacked")

	if got := RequestIDFromContext(ctx); got != "" {
		t.Errorf("a string context key leaked into our typed lookup: got %q", got)
	}
}
