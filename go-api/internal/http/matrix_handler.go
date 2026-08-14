package http

import (
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/domain"
	"github.com/kevincalle/itsg-challenge/go-api/internal/logging"
	"github.com/kevincalle/itsg-challenge/go-api/internal/qr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/stats"
)

type Factorizer interface {
	Factorize(m domain.Matrix) (qr.Result, error)
}

type MatrixHandler struct {
	factorizer   Factorizer
	statistics   stats.Calculator
	maxDimension int
}

func NewMatrixHandler(factorizer Factorizer, statistics stats.Calculator, maxDimension int) *MatrixHandler {
	return &MatrixHandler{
		factorizer:   factorizer,
		statistics:   statistics,
		maxDimension: maxDimension,
	}
}

type factorizeRequest struct {
	Matrix *[][]float64 `json:"matrix"`
}

type factorizeResponse struct {
	Q          [][]float64      `json:"q"`
	R          [][]float64      `json:"r"`
	Statistics stats.Statistics `json:"statistics"`
	Meta       responseMeta     `json:"meta"`
}

type responseMeta struct {
	Rows       int   `json:"rows"`
	Cols       int   `json:"cols"`
	DurationMs int64 `json:"durationMs"`
}

// POST /api/v1/matrix/factorize
// If the statistics service fails, the whole request fails (502/504).
func (h *MatrixHandler) Factorize(c *fiber.Ctx) error {
	ctx := c.UserContext()
	log := logging.FromContext(ctx)
	start := time.Now()

	var req factorizeRequest
	if err := c.BodyParser(&req); err != nil {
		return apperr.BadRequest("request body must be valid JSON").WithCause(err)
	}

	if req.Matrix == nil {
		return apperr.Validation(
			"the matrix field is required",
			apperr.FieldError{Field: "matrix", Message: "is required"},
		)
	}

	matrix, err := domain.NewMatrix(*req.Matrix, h.maxDimension)
	if err != nil {
		return err
	}

	log.InfoContext(ctx, "starting qr factorization", "rows", matrix.Rows(), "cols", matrix.Cols())

	qrStart := time.Now()
	result, err := h.factorizer.Factorize(matrix)
	if err != nil {
		return err
	}
	qrElapsed := time.Since(qrStart)

	log.InfoContext(ctx, "qr factorization completed",
		"duration_ms", qrElapsed.Milliseconds(),
		"q_rows", result.Q.Rows(), "q_cols", result.Q.Cols(),
		"r_rows", result.R.Rows(), "r_cols", result.R.Cols(),
	)

	statistics, err := h.statistics.Calculate(ctx, matrix, matrix, result.Q, result.R, currentBearerToken(c))
	if err != nil {
		return err
	}

	elapsed := time.Since(start)
	log.InfoContext(ctx, "factorization pipeline completed", "duration_ms", elapsed.Milliseconds())

	return respondOK(c, factorizeResponse{
		Q:          result.Q.Data(),
		R:          result.R.Data(),
		Statistics: statistics,
		Meta: responseMeta{
			Rows:       matrix.Rows(),
			Cols:       matrix.Cols(),
			DurationMs: elapsed.Milliseconds(),
		},
	})
}

func currentBearerToken(c *fiber.Ctx) string {
	token, err := bearerToken(c)
	if err != nil {
		return ""
	}
	return token
}
