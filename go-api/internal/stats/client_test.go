package stats

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/domain"
	"github.com/kevincalle/itsg-challenge/go-api/internal/logging"
)

const testMaxDim = 100

// These tests use httptest.Server rather than a mocked http.RoundTripper.
//
// The reason is that the behaviour we care about here IS the network behaviour:
// timeouts, status-code classification, connection refusal. A mocked transport
// would let us assert what we already believe, whereas a real (loopback) server
// exercises the actual net/http code paths - including the timeout plumbing that
// is easy to get wrong.

func mustMatrix(t *testing.T, data [][]float64) domain.Matrix {
	t.Helper()
	m, err := domain.NewMatrix(data, testMaxDim)
	if err != nil {
		t.Fatalf("invalid test fixture: %v", err)
	}
	return m
}

func testMatrices(t *testing.T) (domain.Matrix, domain.Matrix, domain.Matrix, domain.Matrix) {
	t.Helper()
	original := mustMatrix(t, [][]float64{{1, 2}, {3, 4}})
	rotated := mustMatrix(t, [][]float64{{3, 1}, {4, 2}})
	q := mustMatrix(t, [][]float64{{1, 0}, {0, 1}})
	r := mustMatrix(t, [][]float64{{4, 1}, {0, 3}})
	return original, rotated, q, r
}

func TestCalculate_Success(t *testing.T) {
	expected := Statistics{
		Max: 4, Min: 0, Average: 1.125, Sum: 9,
		AnyDiagonal: true,
		Diagonal: DiagonalFlags{
			Original: false,
			Rotated:  false,
			Q:        true,
			R:        false,
		},
	}

	var gotPath, gotAuth, gotRequestID, gotContentType string
	var gotPayload requestPayload

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotRequestID = r.Header.Get("X-Request-ID")
		gotContentType = r.Header.Get("Content-Type")

		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotPayload)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(responsePayload{Data: expected})
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, 5*time.Second)

	ctx := logging.WithRequestID(context.Background(), "trace-xyz")
	original, rotated, q, r := testMatrices(t)

	got, err := client.Calculate(ctx, original, rotated, q, r, "test-token")
	if err != nil {
		t.Fatalf("Calculate: %v", err)
	}

	if got != expected {
		t.Errorf("statistics = %+v, want %+v", got, expected)
	}
	if gotPath != "/api/v1/statistics" {
		t.Errorf("path = %q, want %q", gotPath, "/api/v1/statistics")
	}
	if gotAuth != "Bearer test-token" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer test-token")
	}
	// Correlation must survive the service hop, otherwise cross-service tracing breaks.
	if gotRequestID != "trace-xyz" {
		t.Errorf("X-Request-ID = %q, want %q", gotRequestID, "trace-xyz")
	}
	if gotContentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotContentType)
	}
	if len(gotPayload.Q) != 2 || len(gotPayload.R) != 2 {
		t.Errorf("payload did not carry both matrices: %+v", gotPayload)
	}
}

// TestCalculate_TrailingSlashInBaseURL guards against a "//api/v1/..." path, which
// some routers treat as a different (404) route.
func TestCalculate_TrailingSlashInBaseURL(t *testing.T) {
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewEncoder(w).Encode(responsePayload{Data: Statistics{}})
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL+"/", 5*time.Second)
	original, rotated, q, r := testMatrices(t)

	if _, err := client.Calculate(context.Background(), original, rotated, q, r, ""); err != nil {
		t.Fatalf("Calculate: %v", err)
	}
	if gotPath != "/api/v1/statistics" {
		t.Errorf("path = %q, want %q (a trailing slash in the base URL must be trimmed)",
			gotPath, "/api/v1/statistics")
	}
}

// TestCalculate_Timeout verifies the mandatory client timeout is enforced and
// classified as 504 rather than a generic 500.
func TestCalculate_Timeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release // hang until the test finishes
	}))
	defer func() {
		close(release)
		server.Close()
	}()

	// A very short timeout keeps the test fast while exercising the real path.
	client := NewHTTPClient(server.URL, 50*time.Millisecond)
	original, rotated, q, r := testMatrices(t)

	_, err := client.Calculate(context.Background(), original, rotated, q, r, "")
	if err == nil {
		t.Fatal("expected a timeout error, got nil")
	}

	var appErr *apperr.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperr.Error, got %T", err)
	}
	if appErr.Code != apperr.CodeUpstreamTimeout {
		t.Errorf("code = %q, want %q", appErr.Code, apperr.CodeUpstreamTimeout)
	}
	if appErr.HTTPStatus() != http.StatusGatewayTimeout {
		t.Errorf("status = %d, want 504", appErr.HTTPStatus())
	}
}

// TestCalculate_ContextCancellation verifies a cancelled request stops promptly
// instead of holding a goroutine until the client timeout expires.
func TestCalculate_ContextCancellation(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer func() {
		close(release)
		server.Close()
	}()

	client := NewHTTPClient(server.URL, 30*time.Second)
	original, rotated, q, r := testMatrices(t)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	_, err := client.Calculate(ctx, original, rotated, q, r, "")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected an error after cancellation, got nil")
	}
	// Must abort on cancellation, NOT wait out the 30s client timeout.
	if elapsed > 5*time.Second {
		t.Errorf("took %v: the request did not honour context cancellation", elapsed)
	}
}

func TestCalculate_UpstreamUnreachable(t *testing.T) {
	// Start and immediately close a server so the port is closed but valid.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close()

	client := NewHTTPClient(url, time.Second)
	original, rotated, q, r := testMatrices(t)

	_, err := client.Calculate(context.Background(), original, rotated, q, r, "")
	if err == nil {
		t.Fatal("expected an error for an unreachable upstream, got nil")
	}

	var appErr *apperr.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperr.Error, got %T", err)
	}
	if appErr.Code != apperr.CodeUpstreamUnavailable {
		t.Errorf("code = %q, want %q", appErr.Code, apperr.CodeUpstreamUnavailable)
	}
	if appErr.HTTPStatus() != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", appErr.HTTPStatus())
	}
}

// TestCalculate_UpstreamErrorStatuses verifies status classification.
//
// The 4xx case is the interesting one: a 400 from Node means WE built a bad
// request, which is our bug, so it must surface as a 500 rather than blaming the
// end user with a 4xx they cannot act on.
func TestCalculate_UpstreamErrorStatuses(t *testing.T) {
	testCases := []struct {
		name           string
		upstreamStatus int
		expectedCode   apperr.Code
		expectedStatus int
	}{
		{"upstream 400 is our bug", http.StatusBadRequest, apperr.CodeInternal, http.StatusInternalServerError},
		{"upstream 401 is our bug", http.StatusUnauthorized, apperr.CodeInternal, http.StatusInternalServerError},
		{"upstream 422 is our bug", http.StatusUnprocessableEntity, apperr.CodeInternal, http.StatusInternalServerError},
		{"upstream 500 is a dependency failure", http.StatusInternalServerError, apperr.CodeUpstreamUnavailable, http.StatusBadGateway},
		{"upstream 503 is a dependency failure", http.StatusServiceUnavailable, apperr.CodeUpstreamUnavailable, http.StatusBadGateway},
		{"upstream 504 stays a timeout", http.StatusGatewayTimeout, apperr.CodeUpstreamTimeout, http.StatusGatewayTimeout},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.upstreamStatus)
				_, _ = w.Write([]byte(`{"error":{"code":"SOME_CODE","message":"upstream detail"}}`))
			}))
			defer server.Close()

			client := NewHTTPClient(server.URL, 5*time.Second)
			original, rotated, q, r := testMatrices(t)

			_, err := client.Calculate(context.Background(), original, rotated, q, r, "")
			if err == nil {
				t.Fatalf("expected an error for upstream status %d", tc.upstreamStatus)
			}

			var appErr *apperr.Error
			if !errors.As(err, &appErr) {
				t.Fatalf("expected *apperr.Error, got %T", err)
			}
			if appErr.Code != tc.expectedCode {
				t.Errorf("code = %q, want %q", appErr.Code, tc.expectedCode)
			}
			if appErr.HTTPStatus() != tc.expectedStatus {
				t.Errorf("status = %d, want %d", appErr.HTTPStatus(), tc.expectedStatus)
			}
		})
	}
}

func TestCalculate_MalformedUpstreamResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`this is not json`))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, 5*time.Second)
	original, rotated, q, r := testMatrices(t)

	_, err := client.Calculate(context.Background(), original, rotated, q, r, "")
	if err == nil {
		t.Fatal("expected an error for a malformed upstream body, got nil")
	}

	var appErr *apperr.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperr.Error, got %T", err)
	}
	if appErr.Code != apperr.CodeUpstreamUnavailable {
		t.Errorf("code = %q, want %q", appErr.Code, apperr.CodeUpstreamUnavailable)
	}
}

// TestCalculate_OmitsAuthorizationWhenTokenIsEmpty verifies we do not send a
// meaningless "Bearer " header, which some gateways reject outright.
func TestCalculate_OmitsAuthorizationWhenTokenIsEmpty(t *testing.T) {
	var hasAuthHeader bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, hasAuthHeader = r.Header["Authorization"]
		_ = json.NewEncoder(w).Encode(responsePayload{Data: Statistics{}})
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, 5*time.Second)
	original, rotated, q, r := testMatrices(t)

	if _, err := client.Calculate(context.Background(), original, rotated, q, r, ""); err != nil {
		t.Fatalf("Calculate: %v", err)
	}
	if hasAuthHeader {
		t.Error("an Authorization header was sent despite an empty token")
	}
}

func TestHealth(t *testing.T) {
	t.Run("healthy upstream", func(t *testing.T) {
		var gotPath string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		client := NewHTTPClient(server.URL, time.Second)
		if err := client.Health(context.Background()); err != nil {
			t.Errorf("Health: %v", err)
		}
		if gotPath != "/health/live" {
			t.Errorf("path = %q, want %q", gotPath, "/health/live")
		}
	})

	t.Run("unhealthy upstream", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()

		client := NewHTTPClient(server.URL, time.Second)
		if err := client.Health(context.Background()); err == nil {
			t.Error("expected an error for an unhealthy upstream, got nil")
		}
	})

	t.Run("unreachable upstream", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := server.URL
		server.Close()

		client := NewHTTPClient(url, time.Second)
		if err := client.Health(context.Background()); err == nil {
			t.Error("expected an error for an unreachable upstream, got nil")
		}
	})
}
