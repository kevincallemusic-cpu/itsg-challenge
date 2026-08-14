package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"testing"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
)

// TestRequestLogger_LogsTheRealStatus is a REGRESSION TEST for a bug found by
// reading smoke-test log output rather than by any assertion.
//
// THE BUG: Fiber invokes the central ErrorHandler only AFTER the middleware chain
// unwinds. So inside RequestLogger, c.Response().StatusCode() still returns the
// default 200 for any request whose handler returned an error. Every 4xx and 5xx
// was therefore logged as "status=200" at INFO level.
//
// WHY IT IS SERIOUS: production dashboards would report a 100% success rate during
// a total outage, and no ERROR-level alert would ever fire. Observability that
// lies is worse than no observability, because it actively suppresses
// investigation. A green dashboard during an incident is how a 5-minute fix
// becomes a 5-hour one.
//
// This test asserts on the log OUTPUT, which is the only way to catch it: the HTTP
// response was always correct, so no response-level assertion could ever have
// detected it.
func TestRequestLogger_LogsTheRealStatus(t *testing.T) {
	testCases := []struct {
		name           string
		body           string
		expectedStatus float64 // JSON numbers decode as float64
		expectedLevel  string
	}{
		{
			name:           "validation failure logs 422 at WARN",
			body:           `{"matrix":[]}`,
			expectedStatus: 422,
			expectedLevel:  "WARN",
		},
		{
			name:           "malformed json logs 400 at WARN",
			body:           `{"matrix":`,
			expectedStatus: 400,
			expectedLevel:  "WARN",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var logBuffer bytes.Buffer

			h := newHarness(t, func(cfg *RouterConfig) {
				// A JSON handler makes the emitted fields machine-assertable.
				cfg.Logger = slog.New(slog.NewJSONHandler(&logBuffer, &slog.HandlerOptions{
					Level: slog.LevelDebug,
				}))
			})

			resp := h.do(t, http.MethodPost, "/api/v1/matrix/factorize", tc.body, h.token)

			// Sanity check: the RESPONSE was always correct, even with the bug present.
			if float64(resp.StatusCode) != tc.expectedStatus {
				t.Fatalf("response status = %d, want %v", resp.StatusCode, tc.expectedStatus)
			}

			entry := findLogEntry(t, logBuffer.Bytes(), "request completed")
			if entry == nil {
				t.Fatal(`no "request completed" log entry was emitted`)
			}

			if got := entry["status"]; got != tc.expectedStatus {
				t.Errorf("logged status = %v, want %v.\n"+
					"The request logger is reporting a status that does not match the response. "+
					"This makes failures invisible to monitoring.", got, tc.expectedStatus)
			}

			if got := entry["level"]; got != tc.expectedLevel {
				t.Errorf("log level = %v, want %v. "+
					"Failures logged at INFO will not trigger alerting.", got, tc.expectedLevel)
			}
		})
	}
}

// TestRequestLogger_ServerErrorsLogAtErrorLevel verifies 5xx responses are logged at
// ERROR so that alerting rules keyed on severity actually fire.
func TestRequestLogger_ServerErrorsLogAtErrorLevel(t *testing.T) {
	var logBuffer bytes.Buffer

	h := newHarness(t, func(cfg *RouterConfig) {
		cfg.Logger = slog.New(slog.NewJSONHandler(&logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
		cfg.Factorizer = failingFactorizer{err: errors.New("boom")}
	})

	resp := h.do(t, http.MethodPost, "/api/v1/matrix/factorize",
		map[string]any{"matrix": [][]float64{{1, 2}, {3, 4}}}, h.token)

	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}

	entry := findLogEntry(t, logBuffer.Bytes(), "request completed")
	if entry == nil {
		t.Fatal(`no "request completed" log entry was emitted`)
	}
	if got := entry["status"]; got != float64(500) {
		t.Errorf("logged status = %v, want 500", got)
	}
	if got := entry["level"]; got != "ERROR" {
		t.Errorf("log level = %v, want ERROR: a 500 that logs below ERROR will not page anyone", got)
	}
}

// TestRequestLogger_SuccessLogsAtInfo confirms we did not overcorrect and start
// logging healthy traffic as failures.
func TestRequestLogger_SuccessLogsAtInfo(t *testing.T) {
	var logBuffer bytes.Buffer

	h := newHarness(t, func(cfg *RouterConfig) {
		cfg.Logger = slog.New(slog.NewJSONHandler(&logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})

	resp := h.do(t, http.MethodPost, "/api/v1/matrix/factorize",
		map[string]any{"matrix": [][]float64{{4, 1}, {2, 3}}}, h.token)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	entry := findLogEntry(t, logBuffer.Bytes(), "request completed")
	if entry == nil {
		t.Fatal(`no "request completed" log entry was emitted`)
	}
	if got := entry["status"]; got != float64(200) {
		t.Errorf("logged status = %v, want 200", got)
	}
	if got := entry["level"]; got != "INFO" {
		t.Errorf("log level = %v, want INFO", got)
	}
	// The authenticated identity must be attributable for audit purposes.
	if got := entry["username"]; got != testUsername {
		t.Errorf("logged username = %v, want %q", got, testUsername)
	}
	if entry["request_id"] == nil || entry["request_id"] == "" {
		t.Error("log entry is missing request_id, breaking cross-service correlation")
	}
	if entry["duration_ms"] == nil {
		t.Error("log entry is missing duration_ms, so response time cannot be monitored")
	}
}

// TestStatusFromError verifies the shared mapping used by the request logger agrees
// with apperr's own status mapping.
func TestStatusFromError(t *testing.T) {
	testCases := []struct {
		name     string
		err      error
		expected int
	}{
		{"validation", apperr.Validation("bad"), http.StatusUnprocessableEntity},
		{"bad request", apperr.BadRequest("bad"), http.StatusBadRequest},
		{"unauthorized", apperr.Unauthorized("nope"), http.StatusUnauthorized},
		{"upstream unavailable", apperr.UpstreamUnavailable("down"), http.StatusBadGateway},
		{"upstream timeout", apperr.UpstreamTimeout("slow"), http.StatusGatewayTimeout},
		{"internal", apperr.Internal("boom"), http.StatusInternalServerError},
		{"unknown error becomes 500", errors.New("surprise"), http.StatusInternalServerError},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := statusFromError(tc.err); got != tc.expected {
				t.Errorf("statusFromError = %d, want %d", got, tc.expected)
			}
		})
	}
}

// TestSanitizeRequestID unit-tests the log-injection guard.
func TestSanitizeRequestID(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected string
	}{
		{"valid uuid", "550e8400-e29b-41d4-a716-446655440000", "550e8400-e29b-41d4-a716-446655440000"},
		{"valid with underscores and dots", "trace_1.2-3", "trace_1.2-3"},
		{"empty", "", ""},
		// Newlines would let an attacker forge log entries.
		{"newline injection", "abc\ndef", ""},
		{"carriage return injection", "abc\rdef", ""},
		// ANSI escapes can corrupt a terminal reading the logs.
		{"ansi escape", "abc\x1b[31mred", ""},
		{"null byte", "abc\x00def", ""},
		{"spaces", "abc def", ""},
		{"json injection", `abc","level":"fake`, ""},
		{"too long", string(make([]byte, maxInboundRequestIDLength+1)), ""},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeRequestID(tc.input); got != tc.expected {
				t.Errorf("sanitizeRequestID(%q) = %q, want %q", tc.input, got, tc.expected)
			}
		})
	}
}

// findLogEntry returns the first JSON log line whose msg matches, or nil.
func findLogEntry(t *testing.T, logOutput []byte, message string) map[string]any {
	t.Helper()

	for _, line := range bytes.Split(logOutput, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			continue // not a JSON log line
		}
		if entry["msg"] == message {
			return entry
		}
	}
	return nil
}
