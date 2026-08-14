package http

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"golang.org/x/crypto/bcrypt"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/auth"
	"github.com/kevincalle/itsg-challenge/go-api/internal/domain"
	"github.com/kevincalle/itsg-challenge/go-api/internal/qr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/rotation"
	"github.com/kevincalle/itsg-challenge/go-api/internal/stats"
)

// These tests exercise the REAL router with the REAL middleware chain: routing,
// auth, validation, error rendering and the response envelope are all under test.
// Only the network boundary (the Node service) is replaced with a double.
//
// This is deliberately an integration test rather than a set of isolated handler
// unit tests. Most bugs in an HTTP layer live in the WIRING - middleware order, a
// route registered outside the protected group, a status mapped wrongly - and unit
// tests that call handler methods directly cannot see any of that.

const (
	testUsername = "demo"
	testPassword = "demo1234"
	testIssuer   = "itsg-go-api"
	testAudience = "itsg-clients"
	testMaxDim   = 10
)

// --- Test doubles ------------------------------------------------------------

// fakeStatistics is a hand-written stub. No mocking framework is needed because
// the interfaces are one method each - which is itself an argument for keeping
// interfaces narrow.
type fakeStatistics struct {
	result Statistics
	err    error
	health error

	// Captured for assertions about what we forwarded.
	gotToken    string
	gotOriginal [][]float64
	gotRotated  [][]float64
	gotQ        [][]float64
	gotR        [][]float64
	calls       int
}

// Statistics aliases the stats package type for brevity in this file.
type Statistics = stats.Statistics

func (f *fakeStatistics) Calculate(_ context.Context, original, rotated, q, r domain.Matrix, token string) (Statistics, error) {
	f.calls++
	f.gotToken = token
	f.gotOriginal = original.Data()
	f.gotRotated = rotated.Data()
	f.gotQ = q.Data()
	f.gotR = r.Data()
	if f.err != nil {
		return Statistics{}, f.err
	}
	return f.result, nil
}

func (f *fakeStatistics) Health(context.Context) error { return f.health }

// failingFactorizer lets us assert that a QR failure propagates correctly without
// needing a matrix that actually breaks gonum.
type failingFactorizer struct{ err error }

func (f failingFactorizer) Factorize(domain.Matrix) (qr.Result, error) {
	return qr.Result{}, f.err
}

// --- Harness -----------------------------------------------------------------

type harness struct {
	app        *fiber.App
	statistics *fakeStatistics
	token      string
}

func newHarness(t *testing.T, opts ...func(*RouterConfig)) *harness {
	t.Helper()

	issuer := newTestIssuer(t)
	verifier := auth.NewVerifier(issuer.PublicKey(), testIssuer, testAudience)

	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hashing test password: %v", err)
	}

	statistics := &fakeStatistics{
		result: Statistics{
			Max: 10, Min: -2, Average: 2.5, Sum: 20,
			AnyDiagonal: true,
			Diagonal: stats.DiagonalFlags{
				Original: false,
				Rotated:  false,
				Q:        false,
				R:        true,
			},
		},
	}

	cfg := RouterConfig{
		// Discard log output so test runs stay readable. The logger is still exercised.
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Verifier:     verifier,
		Issuer:       issuer,
		Credentials:  auth.NewDemoCredentialStore(testUsername, string(hash)),
		Factorizer:   qr.NewService(),
		Rotator:      rotation.NewService(),
		Statistics:   statistics,
		MaxDimension: testMaxDim,
		Version:      "test",
		AllowOrigins: "http://localhost:5173",
	}
	for _, opt := range opts {
		opt(&cfg)
	}

	token, _, err := issuer.Issue(testUsername)
	if err != nil {
		t.Fatalf("issuing test token: %v", err)
	}

	return &harness{
		app:        NewRouter(cfg),
		statistics: statistics,
		token:      token,
	}
}

func newTestIssuer(t *testing.T) *auth.Issuer {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating test key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshalling test key: %v", err)
	}

	path := filepath.Join(t.TempDir(), "jwt_private.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatalf("writing test key: %v", err)
	}

	issuer, err := auth.NewIssuer(path, testIssuer, testAudience, 15*time.Minute)
	if err != nil {
		t.Fatalf("auth.NewIssuer: %v", err)
	}
	return issuer
}

// do executes a request against the app. Fiber's Test() runs the full middleware
// chain in-process - no port binding, so tests are fast and parallel-safe.
func (h *harness) do(t *testing.T, method, path string, body any, token string) *http.Response {
	t.Helper()

	var reader io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			// Raw string bodies let us send deliberately malformed JSON.
			reader = strings.NewReader(v)
		default:
			encoded, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("encoding request body: %v", err)
			}
			reader = bytes.NewReader(encoded)
		}
	}

	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := h.app.Test(req, -1) // -1: no timeout, we control the doubles
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	return resp
}

func decodeError(t *testing.T, resp *http.Response) errorEnvelope {
	t.Helper()
	var body errorEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decoding error envelope: %v", err)
	}
	return body
}

// --- Authentication ----------------------------------------------------------

func TestLogin(t *testing.T) {
	h := newHarness(t)

	t.Run("valid credentials return a token", func(t *testing.T) {
		resp := h.do(t, http.MethodPost, "/api/v1/auth/login",
			map[string]string{"username": testUsername, "password": testPassword}, "")

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}

		var body struct {
			Data loginResponse `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if body.Data.AccessToken == "" {
			t.Error("accessToken is empty")
		}
		if body.Data.TokenType != "Bearer" {
			t.Errorf("tokenType = %q, want %q", body.Data.TokenType, "Bearer")
		}
		if body.Data.ExpiresIn <= 0 {
			t.Errorf("expiresIn = %d, want a positive value", body.Data.ExpiresIn)
		}
	})

	t.Run("rejects bad credentials with 401", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			username string
			password string
		}{
			{"wrong password", testUsername, "nope"},
			{"unknown user", "attacker", testPassword},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resp := h.do(t, http.MethodPost, "/api/v1/auth/login",
					map[string]string{"username": tc.username, "password": tc.password}, "")

				if resp.StatusCode != http.StatusUnauthorized {
					t.Fatalf("status = %d, want 401", resp.StatusCode)
				}
				// RFC 7235: a 401 must tell the client which scheme to use.
				if got := resp.Header.Get("WWW-Authenticate"); !strings.Contains(got, "Bearer") {
					t.Errorf("WWW-Authenticate = %q, expected it to mention Bearer", got)
				}
			})
		}
	})

	t.Run("missing fields return 422 with field details", func(t *testing.T) {
		resp := h.do(t, http.MethodPost, "/api/v1/auth/login", map[string]string{}, "")

		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", resp.StatusCode)
		}
		body := decodeError(t, resp)
		if len(body.Error.Details) != 2 {
			t.Errorf("expected 2 field errors, got %d: %+v", len(body.Error.Details), body.Error.Details)
		}
	})

	t.Run("malformed JSON returns 400", func(t *testing.T) {
		resp := h.do(t, http.MethodPost, "/api/v1/auth/login", `{"username":`, "")
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", resp.StatusCode)
		}
	})
}

// TestProtectedRoute_RequiresValidToken verifies the middleware is actually wired
// to the route group. A handler unit test would pass even if Authenticate had
// never been registered - which is precisely the bug that matters.
func TestProtectedRoute_RequiresValidToken(t *testing.T) {
	h := newHarness(t)
	validBody := map[string]any{"matrix": [][]float64{{1, 2}, {3, 4}}}

	testCases := []struct {
		name       string
		authHeader string
	}{
		{"no authorization header", ""},
		{"empty bearer token", "Bearer "},
		{"wrong scheme", "Basic dXNlcjpwYXNz"},
		{"garbage token", "Bearer not-a-jwt"},
		{"token from another issuer", "Bearer eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJhdHRhY2tlciJ9.bad"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, _ := json.Marshal(validBody)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/matrix/factorize", bytes.NewReader(encoded))
			req.Header.Set("Content-Type", "application/json")
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}

			resp, err := h.app.Test(req, -1)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", resp.StatusCode)
			}

			// A rejected request must never reach the business logic.
			if h.statistics.calls != 0 {
				t.Errorf("statistics service was called %d times for an unauthorised request", h.statistics.calls)
			}
		})
	}
}

// TestCaseInsensitiveBearerScheme documents RFC 7235 compliance: auth scheme names
// are case-insensitive, so rejecting "bearer" would break valid clients.
func TestCaseInsensitiveBearerScheme(t *testing.T) {
	h := newHarness(t)

	encoded, _ := json.Marshal(map[string]any{"matrix": [][]float64{{1, 2}, {3, 4}}})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/matrix/factorize", bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "bearer "+h.token)

	resp, err := h.app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200: the Bearer scheme must be matched case-insensitively", resp.StatusCode)
	}
}

// --- Factorize happy path ----------------------------------------------------

func TestFactorize_Success(t *testing.T) {
	h := newHarness(t)

	resp := h.do(t, http.MethodPost, "/api/v1/matrix/factorize",
		map[string]any{"matrix": [][]float64{{4, 1}, {2, 3}}}, h.token)

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 200. body: %s", resp.StatusCode, body)
	}

	var body struct {
		Data factorizeResponse `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decoding response: %v", err)
	}

	if len(body.Data.Q) != 2 || len(body.Data.Q[0]) != 2 {
		t.Errorf("Q should be 2x2, got %dx%d", len(body.Data.Q), len(body.Data.Q[0]))
	}
	if len(body.Data.R) != 2 || len(body.Data.R[0]) != 2 {
		t.Errorf("R should be 2x2, got %dx%d", len(body.Data.R), len(body.Data.R[0]))
	}
	if body.Data.Statistics.Sum != 20 {
		t.Errorf("statistics were not passed through: Sum = %v, want 20", body.Data.Statistics.Sum)
	}
	if body.Data.Meta.Rows != 2 || body.Data.Meta.Cols != 2 {
		t.Errorf("meta = %dx%d, want 2x2", body.Data.Meta.Rows, body.Data.Meta.Cols)
	}

	// Every response must carry a correlation ID.
	if resp.Header.Get("X-Request-ID") == "" {
		t.Error("X-Request-ID response header is missing")
	}
}

// TestFactorize_ForwardsBearerToken verifies the JWT actually reaches the Node
// service. If this regressed, the statistics service would be effectively
// unauthenticated and nothing else would fail.
func TestFactorize_ForwardsBearerToken(t *testing.T) {
	h := newHarness(t)

	h.do(t, http.MethodPost, "/api/v1/matrix/factorize",
		map[string]any{"matrix": [][]float64{{1, 0}, {0, 1}}}, h.token)

	if h.statistics.gotToken != h.token {
		t.Errorf("token was not forwarded to the statistics service:\n  got:  %q\n  want: %q",
			h.statistics.gotToken, h.token)
	}
}

// TestFactorize_PropagatesInboundRequestID verifies distributed tracing works: a
// caller-supplied ID must survive rather than being replaced.
func TestFactorize_PropagatesInboundRequestID(t *testing.T) {
	h := newHarness(t)
	const inboundID = "trace-abc-123"

	encoded, _ := json.Marshal(map[string]any{"matrix": [][]float64{{1, 0}, {0, 1}}})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/matrix/factorize", bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("X-Request-ID", inboundID)

	resp, err := h.app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	if got := resp.Header.Get("X-Request-ID"); got != inboundID {
		t.Errorf("X-Request-ID = %q, want the inbound value %q", got, inboundID)
	}
}

// TestRequestID_RejectsInjectionAttempt verifies we do not echo attacker-controlled
// control characters, which would enable log forging.
func TestRequestID_RejectsInjectionAttempt(t *testing.T) {
	h := newHarness(t)

	malicious := "abc\ndef INFO fake-log-entry"

	encoded, _ := json.Marshal(map[string]any{"matrix": [][]float64{{1, 0}, {0, 1}}})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/matrix/factorize", bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("X-Request-ID", malicious)

	resp, err := h.app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}

	got := resp.Header.Get("X-Request-ID")
	if strings.Contains(got, "\n") || got == malicious {
		t.Errorf("a request ID containing control characters was accepted: %q", got)
	}
	if got == "" {
		t.Error("expected a generated replacement request ID, got an empty header")
	}
}

// --- Validation --------------------------------------------------------------

func TestFactorize_Validation(t *testing.T) {
	h := newHarness(t)

	testCases := []struct {
		name           string
		body           any
		expectedStatus int
		expectedCode   apperr.Code
		expectedField  string
	}{
		{
			name:           "missing matrix field",
			body:           map[string]any{},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedCode:   apperr.CodeValidation,
			expectedField:  "matrix",
		},
		{
			name:           "null matrix",
			body:           map[string]any{"matrix": nil},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedCode:   apperr.CodeValidation,
			expectedField:  "matrix",
		},
		{
			name:           "empty matrix",
			body:           map[string]any{"matrix": [][]float64{}},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedCode:   apperr.CodeValidation,
			expectedField:  "matrix",
		},
		{
			name:           "empty row",
			body:           map[string]any{"matrix": [][]float64{{}}},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedCode:   apperr.CodeValidation,
			expectedField:  "matrix[0]",
		},
		{
			name:           "ragged matrix",
			body:           map[string]any{"matrix": [][]float64{{1, 2, 3}, {4, 5}}},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedCode:   apperr.CodeValidation,
			expectedField:  "matrix[1]",
		},
		{
			name:           "wide matrix is rejected for QR",
			body:           map[string]any{"matrix": [][]float64{{1, 2, 3}, {4, 5, 6}}},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedCode:   apperr.CodeValidation,
			expectedField:  "matrix",
		},
		{
			name:           "exceeds max dimension",
			body:           map[string]any{"matrix": oversizedMatrix(testMaxDim + 1)},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedCode:   apperr.CodeValidation,
			expectedField:  "matrix",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resp := h.do(t, http.MethodPost, "/api/v1/matrix/factorize", tc.body, h.token)

			if resp.StatusCode != tc.expectedStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.expectedStatus)
			}

			body := decodeError(t, resp)
			if body.Error.Code != string(tc.expectedCode) {
				t.Errorf("code = %q, want %q", body.Error.Code, tc.expectedCode)
			}
			if tc.expectedField != "" && !hasDetailField(body.Error.Details, tc.expectedField) {
				t.Errorf("expected a detail for field %q, got %+v", tc.expectedField, body.Error.Details)
			}
			// Every error must be correlatable to a log line.
			if body.Error.RequestID == "" {
				t.Error("error envelope is missing requestId")
			}
			// An invalid request must never reach the downstream service.
			if h.statistics.calls != 0 {
				t.Errorf("statistics service was called for an invalid request")
			}
			h.statistics.calls = 0
		})
	}
}

// TestFactorize_RejectsNonFiniteNumbers covers the NaN / Infinity requirement.
//
// Note these arrive as 400 rather than 422: Go's encoding/json refuses NaN and
// Infinity literals at the PARSE stage, so the body never becomes a valid float
// slice. The domain-level checks still matter for values like 1e400, which parse
// successfully and become +Inf.
func TestFactorize_RejectsNonFiniteNumbers(t *testing.T) {
	h := newHarness(t)

	testCases := []struct {
		name string
		body string
	}{
		{"NaN literal", `{"matrix":[[1,NaN],[3,4]]}`},
		{"Infinity literal", `{"matrix":[[1,Infinity],[3,4]]}`},
		{"-Infinity literal", `{"matrix":[[1,-Infinity],[3,4]]}`},
		{"overflowing exponent becomes +Inf", `{"matrix":[[1,1e400],[3,4]]}`},
		{"string instead of number", `{"matrix":[["a","b"],["c","d"]]}`},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resp := h.do(t, http.MethodPost, "/api/v1/matrix/factorize", tc.body, h.token)

			// Either status is acceptable and correct: 400 for a parse failure, 422 for
			// a value that parsed but failed the finite check. What must NOT happen is a
			// 200 or a 500.
			if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusUnprocessableEntity {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("status = %d, want 400 or 422. body: %s", resp.StatusCode, body)
			}
			if h.statistics.calls != 0 {
				t.Error("statistics service was called with a non-finite matrix")
			}
			h.statistics.calls = 0
		})
	}
}

// --- Upstream failures -------------------------------------------------------

// TestFactorize_UpstreamFailures documents the failure policy: when the statistics
// service fails, the whole request fails with an accurate status. We do NOT return
// a partial 200 containing Q and R with null statistics.
func TestFactorize_UpstreamFailures(t *testing.T) {
	testCases := []struct {
		name           string
		upstreamErr    error
		expectedStatus int
		expectedCode   apperr.Code
	}{
		{
			name:           "unavailable maps to 502",
			upstreamErr:    apperr.UpstreamUnavailable("the statistics service is unavailable"),
			expectedStatus: http.StatusBadGateway,
			expectedCode:   apperr.CodeUpstreamUnavailable,
		},
		{
			name:           "timeout maps to 504",
			upstreamErr:    apperr.UpstreamTimeout("the statistics service did not respond in time"),
			expectedStatus: http.StatusGatewayTimeout,
			expectedCode:   apperr.CodeUpstreamTimeout,
		},
		{
			name:           "unexpected error maps to 500",
			upstreamErr:    errors.New("something completely unexpected"),
			expectedStatus: http.StatusInternalServerError,
			expectedCode:   apperr.CodeInternal,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, func(cfg *RouterConfig) {
				cfg.Statistics = &fakeStatistics{err: tc.upstreamErr}
			})

			resp := h.do(t, http.MethodPost, "/api/v1/matrix/factorize",
				map[string]any{"matrix": [][]float64{{1, 2}, {3, 4}}}, h.token)

			if resp.StatusCode != tc.expectedStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.expectedStatus)
			}

			body := decodeError(t, resp)
			if body.Error.Code != string(tc.expectedCode) {
				t.Errorf("code = %q, want %q", body.Error.Code, tc.expectedCode)
			}
		})
	}
}

// TestInternalErrorsDoNotLeakDetails verifies that internal failure text never
// reaches the client. An error message containing a hostname, path or library
// internal is free reconnaissance for an attacker.
func TestInternalErrorsDoNotLeakDetails(t *testing.T) {
	const secret = "postgres://admin:hunter2@internal-db.prod.local:5432"

	h := newHarness(t, func(cfg *RouterConfig) {
		cfg.Factorizer = failingFactorizer{err: errors.New("connection failed: " + secret)}
	})

	resp := h.do(t, http.MethodPost, "/api/v1/matrix/factorize",
		map[string]any{"matrix": [][]float64{{1, 2}, {3, 4}}}, h.token)

	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading body: %v", err)
	}
	if strings.Contains(string(raw), secret) {
		t.Errorf("SECURITY FAILURE: the response leaked internal error details.\nbody: %s", raw)
	}
	if strings.Contains(string(raw), "hunter2") {
		t.Error("SECURITY FAILURE: the response leaked a credential")
	}
}

// TestPanicIsRecovered verifies the safety net returns a well-formed 500 rather
// than killing the process or emitting a differently shaped body.
func TestPanicIsRecovered(t *testing.T) {
	h := newHarness(t, func(cfg *RouterConfig) {
		cfg.Factorizer = panickingFactorizer{}
	})

	resp := h.do(t, http.MethodPost, "/api/v1/matrix/factorize",
		map[string]any{"matrix": [][]float64{{1, 2}, {3, 4}}}, h.token)

	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}

	// The panic must still be rendered through the STANDARD envelope, so clients
	// need only one error parser.
	body := decodeError(t, resp)
	if body.Error.Code != string(apperr.CodeInternal) {
		t.Errorf("code = %q, want %q", body.Error.Code, apperr.CodeInternal)
	}
	if body.Error.RequestID == "" {
		t.Error("a recovered panic must still carry a requestId")
	}
}

type panickingFactorizer struct{}

func (panickingFactorizer) Factorize(domain.Matrix) (qr.Result, error) {
	panic("simulated library panic")
}

// --- Health ------------------------------------------------------------------

func TestHealthEndpoints(t *testing.T) {
	t.Run("liveness is public and does not depend on upstreams", func(t *testing.T) {
		// The statistics service is DOWN, yet liveness must still return 200.
		// Otherwise an upstream outage would cause the orchestrator to restart every
		// healthy pod - turning a partial outage into a total one.
		h := newHarness(t, func(cfg *RouterConfig) {
			cfg.Statistics = &fakeStatistics{health: errors.New("upstream is down")}
		})

		resp := h.do(t, http.MethodGet, "/health/live", nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200: liveness must not depend on upstream health", resp.StatusCode)
		}
	})

	t.Run("readiness reports 503 when an upstream is down", func(t *testing.T) {
		h := newHarness(t, func(cfg *RouterConfig) {
			cfg.Statistics = &fakeStatistics{health: errors.New("upstream is down")}
		})

		resp := h.do(t, http.MethodGet, "/health/ready", nil, "")
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", resp.StatusCode)
		}
	})

	t.Run("readiness returns 200 when upstreams are healthy", func(t *testing.T) {
		h := newHarness(t)
		resp := h.do(t, http.MethodGet, "/health/ready", nil, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	})
}

// --- Rotation ---------------------------------------------------------------

func TestRotate_Success(t *testing.T) {
	h := newHarness(t)

	t.Run("clockwise 2x2", func(t *testing.T) {
		resp := h.do(t, http.MethodPost, "/api/v1/matrix/rotate",
			map[string]any{"matrix": [][]float64{{1, 2}, {3, 4}}}, h.token)

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}

		var body struct {
			Data struct {
				Rotated   [][]float64 `json:"rotated"`
				Direction string      `json:"direction"`
				Meta      struct {
					OriginalRows int `json:"originalRows"`
					OriginalCols int `json:"originalCols"`
					RotatedRows  int `json:"rotatedRows"`
					RotatedCols  int `json:"rotatedCols"`
				} `json:"meta"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decoding: %v", err)
		}

		expected := [][]float64{{3, 1}, {4, 2}}
		for i := range expected {
			for j := range expected[i] {
				if body.Data.Rotated[i][j] != expected[i][j] {
					t.Errorf("[%d][%d] = %v, want %v", i, j, body.Data.Rotated[i][j], expected[i][j])
				}
			}
		}
		if body.Data.Direction != "clockwise" {
			t.Errorf("direction = %q, want %q", body.Data.Direction, "clockwise")
		}
		if body.Data.Meta.OriginalRows != 2 || body.Data.Meta.RotatedCols != 2 {
			t.Errorf("meta dimensions mismatch")
		}
	})

	t.Run("counterclockwise defaults correctly", func(t *testing.T) {
		resp := h.do(t, http.MethodPost, "/api/v1/matrix/rotate",
			map[string]any{"matrix": [][]float64{{1, 2}, {3, 4}}, "direction": "counterclockwise"}, h.token)

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}

		var body struct {
			Data struct {
				Rotated   [][]float64 `json:"rotated"`
				Direction string      `json:"direction"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decoding: %v", err)
		}
		if body.Data.Direction != "counterclockwise" {
			t.Errorf("direction = %q, want %q", body.Data.Direction, "counterclockwise")
		}
	})
}

func TestRotate_Validation(t *testing.T) {
	h := newHarness(t)

	t.Run("missing matrix returns 422", func(t *testing.T) {
		resp := h.do(t, http.MethodPost, "/api/v1/matrix/rotate", map[string]any{}, h.token)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", resp.StatusCode)
		}
	})

	t.Run("invalid direction returns 422", func(t *testing.T) {
		resp := h.do(t, http.MethodPost, "/api/v1/matrix/rotate",
			map[string]any{"matrix": [][]float64{{1}}, "direction": "invalid"}, h.token)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", resp.StatusCode)
		}
	})

	t.Run("no auth returns 401", func(t *testing.T) {
		resp := h.do(t, http.MethodPost, "/api/v1/matrix/rotate",
			map[string]any{"matrix": [][]float64{{1}}}, "")
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", resp.StatusCode)
		}
	})
}

// --- Framework error translation ---------------------------------------------

// TestUnknownRouteUsesStandardEnvelope verifies even Fiber's own 404 is rendered
// in our shape. Otherwise a client's error parser breaks on a typo'd URL.
func TestUnknownRouteUsesStandardEnvelope(t *testing.T) {
	h := newHarness(t)

	resp := h.do(t, http.MethodGet, "/api/v1/does-not-exist", nil, h.token)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}

	body := decodeError(t, resp)
	if body.Error.Code != string(apperr.CodeNotFound) {
		t.Errorf("code = %q, want %q", body.Error.Code, apperr.CodeNotFound)
	}
}

// --- Helpers -----------------------------------------------------------------

func oversizedMatrix(size int) [][]float64 {
	m := make([][]float64, size)
	for i := range m {
		m[i] = make([]float64, size)
	}
	return m
}

func hasDetailField(details []apperr.FieldError, field string) bool {
	for _, d := range details {
		if d.Field == field {
			return true
		}
	}
	return false
}
