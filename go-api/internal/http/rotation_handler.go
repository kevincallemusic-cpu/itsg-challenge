package http

import (
	"github.com/gofiber/fiber/v2"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/domain"
	"github.com/kevincalle/itsg-challenge/go-api/internal/rotation"
)

// Rotator is the rotation capability this handler needs.
type Rotator interface {
	Rotate(m domain.Matrix, direction rotation.Direction) (rotation.Result, error)
}

// RotationHandler serves the matrix rotation endpoint.
type RotationHandler struct {
	rotator      Rotator
	maxDimension int
}

// NewRotationHandler wires the rotation handler.
func NewRotationHandler(rotator Rotator, maxDimension int) *RotationHandler {
	return &RotationHandler{rotator: rotator, maxDimension: maxDimension}
}

type rotateRequest struct {
	Matrix    *[][]float64 `json:"matrix"`
	Direction string       `json:"direction"`
}

type rotateResponse struct {
	Rotated   [][]float64 `json:"rotated"`
	Direction string      `json:"direction"`
	Meta      struct {
		OriginalRows int `json:"originalRows"`
		OriginalCols int `json:"originalCols"`
		RotatedRows  int `json:"rotatedRows"`
		RotatedCols  int `json:"rotatedCols"`
	} `json:"meta"`
}

// Rotate rotates the input matrix 90 degrees.
//
// POST /api/v1/matrix/rotate
func (h *RotationHandler) Rotate(c *fiber.Ctx) error {
	var req rotateRequest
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

	dir := rotation.Clockwise
	if req.Direction == "counterclockwise" {
		dir = rotation.CounterClockwise
	} else if req.Direction != "" && req.Direction != "clockwise" {
		return apperr.Validation(
			"direction must be 'clockwise' or 'counterclockwise'",
			apperr.FieldError{
				Field:   "direction",
				Message: "must be 'clockwise' or 'counterclockwise'",
			},
		)
	}

	result, err := h.rotator.Rotate(matrix, dir)
	if err != nil {
		return err
	}

	return respondOK(c, rotateResponse{
		Rotated:   result.Rotated.Data(),
		Direction: string(result.Direction),
		Meta: struct {
			OriginalRows int `json:"originalRows"`
			OriginalCols int `json:"originalCols"`
			RotatedRows  int `json:"rotatedRows"`
			RotatedCols  int `json:"rotatedCols"`
		}{
			OriginalRows: matrix.Rows(),
			OriginalCols: matrix.Cols(),
			RotatedRows:  result.Rotated.Rows(),
			RotatedCols:  result.Rotated.Cols(),
		},
	})
}