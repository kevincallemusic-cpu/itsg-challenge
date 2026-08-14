// Package domain holds core types and rules. No framework imports.
package domain

import (
	"fmt"
	"math"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
)

type Matrix struct {
	rows int
	cols int
	data [][]float64
}

func (m Matrix) Rows() int { return m.rows }
func (m Matrix) Cols() int { return m.cols }

// Returns a defensive copy to preserve the invariant.
func (m Matrix) Data() [][]float64 {
	out := make([][]float64, m.rows)
	for i, row := range m.data {
		out[i] = make([]float64, len(row))
		copy(out[i], row)
	}
	return out
}

func NewMatrix(data [][]float64, maxDimension int) (Matrix, error) {
	if len(data) == 0 {
		return Matrix{}, apperr.Validation(
			"matrix must contain at least one row",
			apperr.FieldError{Field: "matrix", Message: "must not be empty"},
		)
	}

	rows := len(data)
	cols := len(data[0])

	if cols == 0 {
		return Matrix{}, apperr.Validation(
			"matrix rows must contain at least one value",
			apperr.FieldError{Field: "matrix[0]", Message: "must not be empty"},
		)
	}

	if rows > maxDimension || cols > maxDimension {
		return Matrix{}, apperr.Validation(
			fmt.Sprintf("matrix dimensions must not exceed %dx%d", maxDimension, maxDimension),
			apperr.FieldError{
				Field:   "matrix",
				Message: fmt.Sprintf("received %dx%d, maximum is %dx%d", rows, cols, maxDimension, maxDimension),
			},
		)
	}

	var details []apperr.FieldError

	for i, row := range data {
		if len(row) != cols {
			details = append(details, apperr.FieldError{
				Field: fmt.Sprintf("matrix[%d]", i),
				Message: fmt.Sprintf(
					"must be rectangular: expected %d columns, got %d", cols, len(row)),
			})
			continue
		}

		for j, v := range row {
			if math.IsNaN(v) {
				details = append(details, apperr.FieldError{
					Field:   fmt.Sprintf("matrix[%d][%d]", i, j),
					Message: "must be a real number, got NaN",
				})
				continue
			}
			if math.IsInf(v, 0) {
				details = append(details, apperr.FieldError{
					Field:   fmt.Sprintf("matrix[%d][%d]", i, j),
					Message: "must be finite, got infinity",
				})
			}
		}
	}

	if len(details) > 0 {
		return Matrix{}, apperr.Validation("matrix validation failed", details...)
	}

	// Defensive copy so caller mutations don't break the invariant.
	cloned := make([][]float64, rows)
	for i, row := range data {
		cloned[i] = make([]float64, cols)
		copy(cloned[i], row)
	}

	return Matrix{rows: rows, cols: cols, data: cloned}, nil
}
