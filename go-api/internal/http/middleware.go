package http

import (
	"log/slog"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/auth"
	"github.com/kevincalle/itsg-challenge/go-api/internal/logging"
)

const (
	// requestIDHeader is the de-facto standard correlation header. Accepting an
	// inbound value (rather than always generating one) means a trace started at
	// the load balancer or frontend stays intact through both services.
	requestIDHeader = "X-Request-ID"

	// usernameLocal is the Fiber locals key holding the authenticated username.
	usernameLocal = "username"

	// maxInboundRequestIDLength bounds an attacker-supplied header so it cannot be
	// used to inflate log volume or storage costs.
	maxInboundRequestIDLength = 128
)

// RequestID assigns a correlation ID to every request and makes it available via
// context, response header, and the request-scoped logger.
//
// This runs FIRST in the chain so that every subsequent middleware - including
// panic recovery and error rendering - can reference the ID. A log line without a
// correlation ID is nearly useless during an incident when you are trying to
// reconstruct one user's failing request out of thousands of concurrent ones.
func RequestID(logger *slog.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		requestID := sanitizeRequestID(c.Get(requestIDHeader))
		if requestID == "" {
			requestID = uuid.NewString()
		}

		// Echo it back so a client (or a user reporting a bug) can quote the exact
		// ID that appears in our logs.
		c.Set(requestIDHeader, requestID)

		// Attach the ID to a derived logger ONCE, here. Every downstream log call
		// then carries it automatically - no handler has to remember to add it,
		// which is the only way this stays consistent as the codebase grows.
		requestLogger := logger.With(
			"request_id", requestID,
			"method", c.Method(),
			"path", c.Path(),
		)

		ctx := logging.WithRequestID(c.UserContext(), requestID)
		ctx = logging.WithLogger(ctx, requestLogger)
		c.SetUserContext(ctx)

		return c.Next()
	}
}

// sanitizeRequestID validates an inbound correlation ID.
//
// Never trust a client-supplied value that ends up in logs. Without this, an
// attacker could inject newlines to forge fake log entries (log injection) or ANSI
// escape sequences to corrupt a terminal reading them. We allow only a
// conservative character set and drop anything else, generating a fresh ID instead.
func sanitizeRequestID(raw string) string {
	if raw == "" || len(raw) > maxInboundRequestIDLength {
		return ""
	}
	for _, r := range raw {
		isAllowed := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.'
		if !isAllowed {
			return ""
		}
	}
	return raw
}

// RequestLogger logs one structured line per completed request.
//
// One line AFTER completion rather than one before and one after: a single event
// containing the status and duration is far easier to aggregate, and halves log
// volume. The "incoming request" record the challenge asks for is emitted at debug
// level, where it is available when tracing but does not double production costs.
func RequestLogger() fiber.Handler {
	return func(c *fiber.Ctx) error {
		ctx := c.UserContext()
		log := logging.FromContext(ctx)

		log.DebugContext(ctx, "incoming request",
			"ip", c.IP(),
			"user_agent", c.Get("User-Agent"),
			"content_length", len(c.Body()),
		)

		start := time.Now()
		err := c.Next()
		elapsed := time.Since(start)

		// Determining the status here is subtler than it looks, and getting it wrong
		// is a serious observability bug.
		//
		// Fiber invokes the central ErrorHandler AFTER the middleware chain unwinds.
		// So when a handler returns an error, c.Response().StatusCode() still holds
		// the default 200 at this point - the error handler has not run yet. Naively
		// reading the response status therefore logs every single failure as
		// "status=200" at INFO level.
		//
		// The consequence in production: dashboards show a 100% success rate during an
		// outage and no ERROR-level alert ever fires. Observability that lies is worse
		// than none, because it actively suppresses investigation.
		//
		// Fix: when an error is present, derive the status from the error itself, using
		// the same mapping the error handler will apply.
		status := c.Response().StatusCode()
		if err != nil {
			status = statusFromError(err)
		}

		attrs := []any{
			"status", status,
			// Milliseconds as an integer, not a formatted string: log backends can
			// aggregate and alert on a number, but not on "12.3ms".
			"duration_ms", elapsed.Milliseconds(),
			"ip", c.IP(),
		}
		if username, ok := c.Locals(usernameLocal).(string); ok && username != "" {
			attrs = append(attrs, "username", username)
		}

		// Level follows severity so that alerting can key on ERROR without being
		// drowned by routine 4xx client mistakes.
		switch {
		case status >= 500:
			log.ErrorContext(ctx, "request completed", attrs...)
		case status >= 400:
			log.WarnContext(ctx, "request completed", attrs...)
		default:
			log.InfoContext(ctx, "request completed", attrs...)
		}

		return err
	}
}

// Recover converts a panic into a 500 instead of letting it kill the process.
//
// Fiber ships a recover middleware, but we use our own so the panic is logged
// through the request-scoped logger (with its request_id and stack trace) and
// rendered through our single error envelope. A panic that returns a differently
// shaped error body than every other failure is a nasty surprise for clients.
//
// Note this is a safety net, not a strategy: the real fix for the gonum shape
// panic is the explicit guard in the QR service. Defence in depth means having
// both.
func Recover() fiber.Handler {
	return func(c *fiber.Ctx) (err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				ctx := c.UserContext()
				logging.FromContext(ctx).ErrorContext(ctx, "recovered from panic",
					"panic", recovered,
					"stack", string(stackTrace()),
				)
				// Return an apperr so the central error handler renders the standard
				// envelope. The panic value itself is never exposed: it routinely
				// contains internal paths and struct contents.
				err = apperr.Internal("an unexpected error occurred")
			}
		}()

		return c.Next()
	}
}

// Authenticate rejects requests without a valid RS256 bearer token.
//
// It is applied per route group rather than globally, because /health and
// /auth/login must remain public. Health checks in particular must never require
// a credential: an orchestrator cannot obtain one, and it would kill the pod.
func Authenticate(verifier *auth.Verifier) fiber.Handler {
	return func(c *fiber.Ctx) error {
		token, err := bearerToken(c)
		if err != nil {
			return err
		}

		claims, err := verifier.Verify(token)
		if err != nil {
			ctx := c.UserContext()
			// Log the REAL reason (via the wrapped cause) while the client receives
			// only a generic message. This is how you stay debuggable without
			// handing an attacker a feedback loop for tuning forged tokens.
			logging.FromContext(ctx).WarnContext(ctx, "token verification failed", "error", err)
			return err
		}

		// Store the identity for downstream handlers and the request log.
		c.Locals(usernameLocal, claims.Username)

		// Enrich the logger so every subsequent line is attributable to a user.
		ctx := c.UserContext()
		ctx = logging.WithLogger(ctx, logging.FromContext(ctx).With("username", claims.Username))
		c.SetUserContext(ctx)

		return c.Next()
	}
}

// bearerToken extracts the credential from the Authorization header.
//
// The scheme comparison is case-insensitive because RFC 7235 defines auth schemes
// as case-insensitive; rejecting "bearer <token>" would be a spec violation that
// breaks legitimate clients for no security benefit.
func bearerToken(c *fiber.Ctx) (string, error) {
	header := c.Get(fiber.HeaderAuthorization)
	if header == "" {
		return "", apperr.Unauthorized("authorization header is required")
	}

	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", apperr.Unauthorized("authorization header must use the Bearer scheme")
	}

	token = strings.TrimSpace(token)
	if token == "" {
		return "", apperr.Unauthorized("bearer token is missing")
	}

	return token, nil
}
