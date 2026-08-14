package http

import (
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/domain"
	"github.com/kevincalle/itsg-challenge/go-api/internal/logging"
	"github.com/kevincalle/itsg-challenge/go-api/internal/rotation"
	"github.com/kevincalle/itsg-challenge/go-api/internal/stats"
)

// Orchestrates the full pipeline: rotate → QR → statistics in one endpoint.
type ProcessHandler struct {
	factorizer   Factorizer
	rotator      Rotator
	statistics   stats.Calculator
	maxDimension int
}

func NewProcessHandler(
	factorizer Factorizer,
	rotator Rotator,
	statistics stats.Calculator,
	maxDimension int,
) *ProcessHandler {
	return &ProcessHandler{
		factorizer:   factorizer,
		rotator:      rotator,
		statistics:   statistics,
		maxDimension: maxDimension,
	}
}

type processRequest struct {
	Matrix *[][]float64 `json:"matrix"`
}

type processResponse struct {
	Original   [][]float64      `json:"original"`
	Rotated    [][]float64      `json:"rotated"`
	QR         qrResult         `json:"qr"`
	Statistics stats.Statistics `json:"statistics"`
	Meta       processMeta      `json:"meta"`
}

type qrResult struct {
	Q [][]float64 `json:"q"`
	R [][]float64 `json:"r"`
}

type processMeta struct {
	OriginalRows int   `json:"originalRows"`
	OriginalCols int   `json:"originalCols"`
	RotatedRows  int   `json:"rotatedRows"`
	RotatedCols  int   `json:"rotatedCols"`
	DurationMs   int64 `json:"durationMs"`
}

// POST /api/v1/matrix/process — rotate 90° clockwise, QR factorize, compute statistics.
func (h *ProcessHandler) Process(c *fiber.Ctx) error {
	ctx := c.UserContext()
	log := logging.FromContext(ctx)
	start := time.Now()

	var req processRequest
	if err := c.BodyParser(&req); err != nil {
		return apperr.BadRequest("request body must be valid JSON").WithCause(err)
	}

	if req.Matrix == nil {
		return apperr.Validation(
			"the matrix field is required",
			apperr.FieldError{Field: "matrix", Message: "is required"},
		)
	}

	original, err := domain.NewMatrix(*req.Matrix, h.maxDimension)
	if err != nil {
		return err
	}

	log.InfoContext(ctx, "starting pipeline", "rows", original.Rows(), "cols", original.Cols())

	// Step 1: Rotate 90° clockwise
	rotResult, err := h.rotator.Rotate(original, rotation.Clockwise)
	if err != nil {
		return err
	}
	rotated := rotResult.Rotated

	log.InfoContext(ctx, "rotation completed", "rotated_rows", rotated.Rows(), "rotated_cols", rotated.Cols())

	// Step 2: QR factorize the rotated matrix
	qrStart := time.Now()
	qrRes, err := h.factorizer.Factorize(rotated)
	if err != nil {
		return err
	}
	qrElapsed := time.Since(qrStart)

	log.InfoContext(ctx, "qr factorization completed",
		"duration_ms", qrElapsed.Milliseconds(),
		"q_rows", qrRes.Q.Rows(), "q_cols", qrRes.Q.Cols(),
		"r_rows", qrRes.R.Rows(), "r_cols", qrRes.R.Cols(),
	)

	// Step 3: Compute statistics across all four matrices
	statistics, err := h.statistics.Calculate(
		ctx, original, rotated, qrRes.Q, qrRes.R, currentBearerToken(c),
	)
	if err != nil {
		return err
	}

	elapsed := time.Since(start)
	log.InfoContext(ctx, "pipeline completed", "duration_ms", elapsed.Milliseconds())

	return respondOK(c, processResponse{
		Original: original.Data(),
		Rotated:  rotated.Data(),
		QR: qrResult{
			Q: qrRes.Q.Data(),
			R: qrRes.R.Data(),
		},
		Statistics: statistics,
		Meta: processMeta{
			OriginalRows: original.Rows(),
			OriginalCols: original.Cols(),
			RotatedRows:  rotated.Rows(),
			RotatedCols:  rotated.Cols(),
			DurationMs:   elapsed.Milliseconds(),
		},
	})
}