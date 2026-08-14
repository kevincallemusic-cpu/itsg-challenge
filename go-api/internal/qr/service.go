// Package qr computes QR factorization using Gonum.
package qr

import (
	"fmt"

	"gonum.org/v1/gonum/mat"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/domain"
)

type Result struct {
	Q domain.Matrix
	R domain.Matrix
}

type Service struct{}

func NewService() *Service { return &Service{} }

// Factorize decomposes A=Q*R. Requires rows >= cols (gonum panics otherwise).
func (s *Service) Factorize(m domain.Matrix) (Result, error) {
	if m.Rows() < m.Cols() {
		return Result{}, apperr.Validation(
			"QR factorization requires a matrix with at least as many rows as columns",
			apperr.FieldError{
				Field: "matrix",
				Message: fmt.Sprintf(
					"received %dx%d: rows (%d) must be >= columns (%d)",
					m.Rows(), m.Cols(), m.Rows(), m.Cols(),
				),
			},
		)
	}

	rows, cols := m.Rows(), m.Cols()
	gonumMatrix := mat.NewDense(rows, cols, flatten(m.Data()))

	var qr mat.QR
	qr.Factorize(gonumMatrix)

	var qMat, rMat mat.Dense
	qr.QTo(&qMat)
	qr.RTo(&rMat)

	qDomain, err := denseToDomain(&qMat, maxDimension(rows, cols))
	if err != nil {
		return Result{}, apperr.Internal("QR factorization produced invalid Q matrix").WithCause(err)
	}

	rDomain, err := denseToDomain(&rMat, maxDimension(rows, cols))
	if err != nil {
		return Result{}, apperr.Internal("QR factorization produced invalid R matrix").WithCause(err)
	}

	return Result{Q: qDomain, R: rDomain}, nil
}

func flatten(data [][]float64) []float64 {
	total := 0
	for _, row := range data {
		total += len(row)
	}
	out := make([]float64, 0, total)
	for _, row := range data {
		out = append(out, row...)
	}
	return out
}

func denseToDomain(d *mat.Dense, maxDim int) (domain.Matrix, error) {
	r, c := d.Dims()
	raw := make([][]float64, r)
	for i := range r {
		raw[i] = make([]float64, c)
		for j := range c {
			raw[i][j] = d.At(i, j)
		}
	}
	return domain.NewMatrix(raw, maxDim)
}

func maxDimension(rows, cols int) int {
	if rows > cols {
		return rows
	}
	return cols
}
