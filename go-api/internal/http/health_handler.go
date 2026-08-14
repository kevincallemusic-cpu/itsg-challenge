package http

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/kevincalle/itsg-challenge/go-api/internal/logging"
)

type DependencyChecker interface {
	Health(ctx context.Context) error
}

// Liveness (process alive) never checks dependencies.
// Readiness (can accept traffic) checks dependencies, returns 503 if unavailable.
type HealthHandler struct {
	statistics DependencyChecker
	version    string
	startedAt  time.Time
}

func NewHealthHandler(statistics DependencyChecker, version string) *HealthHandler {
	return &HealthHandler{
		statistics: statistics,
		version:    version,
		startedAt:  time.Now(),
	}
}

type livenessResponse struct {
	Status    string `json:"status"`
	Version   string `json:"version"`
	UptimeSec int64  `json:"uptimeSeconds"`
}

type readinessResponse struct {
	Status       string            `json:"status"`
	Dependencies map[string]string `json:"dependencies"`
}

// GET /health/live
func (h *HealthHandler) Live(c *fiber.Ctx) error {
	return respondOK(c, livenessResponse{
		Status:    "ok",
		Version:   h.version,
		UptimeSec: int64(time.Since(h.startedAt).Seconds()),
	})
}

// GET /health/ready
func (h *HealthHandler) Ready(c *fiber.Ctx) error {
	ctx := c.UserContext()

	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	dependencies := map[string]string{}
	ready := true

	if err := h.statistics.Health(probeCtx); err != nil {
		logging.FromContext(ctx).WarnContext(ctx, "readiness probe: statistics service is unhealthy",
			"error", err)
		dependencies["statisticsService"] = "unavailable"
		ready = false
	} else {
		dependencies["statisticsService"] = "ok"
	}

	if !ready {
		return c.Status(fiber.StatusServiceUnavailable).JSON(envelope{
			Data: readinessResponse{Status: "unavailable", Dependencies: dependencies},
		})
	}

	return respondOK(c, readinessResponse{Status: "ready", Dependencies: dependencies})
}
