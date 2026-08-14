// Package stats is the outbound adapter for the Node statistics service.
//
// It is the only place in this codebase that knows the Node API exists. Handlers
// depend on the Calculator interface, so if statistics were later moved behind a
// message queue or absorbed into this service, nothing outside this package
// changes. That is the practical payoff of keeping I/O at the edges.
package stats

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/domain"
	"github.com/kevincalle/itsg-challenge/go-api/internal/logging"
)

// Statistics is the aggregate result computed by the Node service.
//
// AnyDiagonal answers the challenge's "whether any matrix is diagonal" question.
// The per-matrix booleans are included because a UI that can only say "one of
// them is diagonal" is less useful than one that can say which.
type Statistics struct {
	Max         float64       `json:"max"`
	Min         float64       `json:"min"`
	Average     float64       `json:"average"`
	Sum         float64       `json:"sum"`
	AnyDiagonal bool          `json:"anyDiagonal"`
	Diagonal    DiagonalFlags `json:"diagonal"`
}

// DiagonalFlags carries per-matrix diagonal checks.
type DiagonalFlags struct {
	Original bool `json:"original"`
	Rotated  bool `json:"rotated"`
	Q        bool `json:"q"`
	R        bool `json:"r"`
}

// Calculator abstracts the statistics computation.
//
// This interface exists for two concrete reasons, not for ceremony:
//  1. It lets handler tests run without a live Node service or an HTTP stub.
//  2. It documents the exact dependency the handler has - one method, nothing more.
//
// It is declared here rather than in the handler package only because both the
// implementation and the DTOs live here; it is still consumed as a narrow seam.
type Calculator interface {
	Calculate(ctx context.Context, original, rotated, q, r domain.Matrix, bearerToken string) (Statistics, error)
}

// requestPayload is the wire format sent to the Node service.
//
// Explicit DTOs rather than reusing domain types: the wire contract and the
// internal model change for different reasons and at different speeds. Coupling
// them means a domain refactor silently becomes a breaking API change.
type requestPayload struct {
	Original [][]float64 `json:"original"`
	Rotated  [][]float64 `json:"rotated"`
	Q        [][]float64 `json:"q"`
	R        [][]float64 `json:"r"`
}

// responsePayload mirrors the Node service's success envelope.
type responsePayload struct {
	Data Statistics `json:"data"`
}

// errorPayload mirrors the Node service's error envelope, so an upstream failure
// can be logged with its real reason instead of an opaque status code.
type errorPayload struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// HTTPClient calls the Node statistics service over HTTP.
type HTTPClient struct {
	baseURL string
	client  *http.Client
}

// NewHTTPClient builds the statistics client.
//
// The timeout is mandatory, not optional. Go's http.DefaultClient has NO timeout:
// a hung downstream service would park request goroutines forever, exhausting
// this service's memory and file descriptors until it dies. An unbounded
// downstream call is one of the most common ways a healthy service is taken down
// by a sick neighbour.
func NewHTTPClient(baseURL string, timeout time.Duration) *HTTPClient {
	return &HTTPClient{
		// Trailing slashes would produce "//api/v1/..." paths, which some routers
		// treat as distinct from the intended route.
		baseURL: strings.TrimRight(baseURL, "/"),
		client: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				// Connection pooling matters here: without reuse, every request pays
				// a fresh TCP (and potentially TLS) handshake, and the service leaks
				// sockets in TIME_WAIT under load.
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 20,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

// Calculate sends all four pipeline matrices to the Node service and returns the
// aggregate statistics.
//
// The bearer token is forwarded rather than re-minted. The Node service therefore
// authenticates the ORIGINAL caller, which keeps a single identity for the whole
// request chain and means the statistics service is never an unauthenticated
// internal endpoint that anyone inside the network could call freely.
func (c *HTTPClient) Calculate(
	ctx context.Context,
	original, rotated, q, r domain.Matrix,
	bearerToken string,
) (Statistics, error) {
	log := logging.FromContext(ctx)

	body, err := json.Marshal(requestPayload{
		Original: original.Data(),
		Rotated:  rotated.Data(),
		Q:        q.Data(),
		R:        r.Data(),
	})
	if err != nil {
		return Statistics{}, apperr.Internal("failed to encode statistics request").WithCause(err)
	}

	url := c.baseURL + "/api/v1/statistics"

	// NewRequestWithContext, not NewRequest: this is what makes the call
	// cancellable. If the end user disconnects, the context is cancelled and we
	// stop waiting on Node instead of doing work whose result nobody will read.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return Statistics{}, apperr.Internal("failed to build statistics request").WithCause(err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	// Propagate the correlation ID so one user action is traceable across both
	// services' logs.
	if requestID := logging.RequestIDFromContext(ctx); requestID != "" {
		req.Header.Set("X-Request-ID", requestID)
	}

	start := time.Now()
	resp, err := c.client.Do(req)
	elapsed := time.Since(start)

	if err != nil {
		return Statistics{}, c.classifyTransportError(ctx, log, err, elapsed)
	}
	defer resp.Body.Close()

	// Bound the response read. An unbounded io.ReadAll on a remote response is a
	// memory-exhaustion vector if the upstream misbehaves or is compromised.
	const maxResponseBytes = 10 << 20 // 10 MiB
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return Statistics{}, apperr.UpstreamUnavailable(
			"failed to read the statistics service response").WithCause(err)
	}

	log.DebugContext(ctx, "statistics service responded",
		"status", resp.StatusCode,
		"duration_ms", elapsed.Milliseconds(),
		"bytes", len(responseBody),
	)

	if resp.StatusCode != http.StatusOK {
		return Statistics{}, c.classifyHTTPError(ctx, log, resp.StatusCode, responseBody, elapsed)
	}

	var payload responsePayload
	if err := json.Unmarshal(responseBody, &payload); err != nil {
		log.ErrorContext(ctx, "statistics service returned an unparseable body",
			"error", err, "body_preview", preview(responseBody))
		return Statistics{}, apperr.UpstreamUnavailable(
			"the statistics service returned a malformed response").WithCause(err)
	}

	return payload.Data, nil
}

// classifyTransportError distinguishes a timeout from a connection failure.
//
// This distinction is not cosmetic: a timeout (504) hints the work may have
// partially happened and that a retry could succeed, while a refused connection
// (502) means the dependency is down. Clients and dashboards need to treat those
// differently, so collapsing both into a generic 500 destroys real signal.
func (c *HTTPClient) classifyTransportError(
	ctx context.Context,
	log interface {
		ErrorContext(context.Context, string, ...any)
	},
	err error,
	elapsed time.Duration,
) error {
	// Client-side cancellation is not an upstream fault. Distinguishing it stops
	// user disconnects from polluting the error rate that pages an on-call engineer.
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		log.ErrorContext(ctx, "statistics request cancelled by the caller",
			"duration_ms", elapsed.Milliseconds())
		return apperr.UpstreamTimeout("the request was cancelled").WithCause(err)
	}

	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		log.ErrorContext(ctx, "statistics service timed out",
			"error", err, "duration_ms", elapsed.Milliseconds())
		return apperr.UpstreamTimeout("the statistics service did not respond in time").WithCause(err)
	}

	log.ErrorContext(ctx, "statistics service is unreachable",
		"error", err, "duration_ms", elapsed.Milliseconds())
	return apperr.UpstreamUnavailable("the statistics service is unavailable").WithCause(err)
}

// classifyHTTPError maps a non-200 upstream status to our own error taxonomy.
func (c *HTTPClient) classifyHTTPError(
	ctx context.Context,
	log interface {
		ErrorContext(context.Context, string, ...any)
	},
	statusCode int,
	body []byte,
	elapsed time.Duration,
) error {
	var upstream errorPayload
	_ = json.Unmarshal(body, &upstream) // best-effort: the body may not be JSON

	log.ErrorContext(ctx, "statistics service returned an error",
		"status", statusCode,
		"upstream_code", upstream.Error.Code,
		"upstream_message", upstream.Error.Message,
		"duration_ms", elapsed.Milliseconds(),
	)

	// A 4xx from Node means WE sent a bad request - a bug on this side, since the
	// payload is machine-generated from an already-validated matrix. Surfacing that
	// as a client-side 4xx would blame the user for our defect, so it becomes a 500.
	if statusCode >= 400 && statusCode < 500 {
		return apperr.Internal(
			"the statistics service rejected an internally generated request",
		).WithCause(fmt.Errorf("upstream status %d: %s", statusCode, upstream.Error.Message))
	}

	if statusCode == http.StatusGatewayTimeout {
		return apperr.UpstreamTimeout("the statistics service timed out").
			WithCause(fmt.Errorf("upstream status %d", statusCode))
	}

	return apperr.UpstreamUnavailable("the statistics service failed to compute statistics").
		WithCause(fmt.Errorf("upstream status %d: %s", statusCode, upstream.Error.Message))
}

// Health probes the statistics service's readiness endpoint.
//
// Used by this service's own /health/ready so an orchestrator can distinguish
// "the process is alive" from "the process can actually serve traffic".
func (c *HTTPClient) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health/live", nil)
	if err != nil {
		return fmt.Errorf("building health request: %w", err)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("statistics service unreachable: %w", err)
	}
	defer resp.Body.Close()
	// Drain the body so the connection can be returned to the idle pool instead of
	// being closed. A leaked connection per health check adds up quickly.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("statistics service is unhealthy: status %d", resp.StatusCode)
	}
	return nil
}

// preview truncates a body for safe logging. Logging an entire upstream response
// can blow up log costs and may capture sensitive data.
func preview(body []byte) string {
	const limit = 256
	if len(body) > limit {
		return string(body[:limit]) + "..."
	}
	return string(body)
}
