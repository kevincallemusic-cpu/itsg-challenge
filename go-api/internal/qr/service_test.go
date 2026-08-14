package qr

import (
	"errors"
	"math"
	"testing"

	"gonum.org/v1/gonum/mat"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
	"github.com/kevincalle/itsg-challenge/go-api/internal/domain"
)

const testMaxDim = 100

// mustMatrix builds a domain.Matrix in tests, failing fast on invalid fixtures.
func mustMatrix(t *testing.T, data [][]float64) domain.Matrix {
	t.Helper()
	m, err := domain.NewMatrix(data, testMaxDim)
	if err != nil {
		t.Fatalf("invalid test fixture: %v", err)
	}
	return m
}

// TestGonumPanicsOnWideMatrix documents the third-party contract our guard
// clause exists to protect against.
//
// This is a "characterisation test": it does not test OUR code, it pins down an
// assumption we have made about a DEPENDENCY. If a future gonum upgrade changes
// this behaviour (e.g. starts returning an error), this test fails and tells us
// our guard's justification has changed. Without it, the comment in Factorize is
// just folklore that nobody re-verifies.
func TestGonumPanicsOnWideMatrix(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected gonum to panic on a matrix with rows < cols, but it did not; " +
				"the guard clause in Factorize may no longer be necessary - re-verify before removing it")
		}
	}()

	a := mat.NewDense(2, 3, []float64{1, 2, 3, 4, 5, 6})
	var factorization mat.QR
	factorization.Factorize(a) // expected to panic with mat.ErrShape
}

func TestFactorize_RejectsWideMatrix(t *testing.T) {
	svc := NewService()

	// 2x3: more columns than rows. Valid as a Matrix, invalid for QR.
	m := mustMatrix(t, [][]float64{
		{1, 2, 3},
		{4, 5, 6},
	})

	_, err := svc.Factorize(m)
	if err == nil {
		t.Fatal("expected an error for a 2x3 matrix, got nil")
	}

	var appErr *apperr.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperr.Error, got %T", err)
	}
	if appErr.Code != apperr.CodeValidation {
		t.Errorf("expected code %q, got %q", apperr.CodeValidation, appErr.Code)
	}
	if appErr.HTTPStatus() != 422 {
		t.Errorf("expected HTTP 422, got %d", appErr.HTTPStatus())
	}
}

// TestFactorize_ReconstructsOriginal is the property that actually matters.
//
// We deliberately do NOT assert on hard-coded Q and R values. QR factorization is
// only unique up to the signs of the columns of Q (and correspondingly the rows
// of R), so different LAPACK implementations legitimately return different but
// equally correct factors. Asserting exact values would produce a test that
// passes on one machine and fails on another.
//
// Instead we assert the DEFINING property: Q*R must reconstruct A.
func TestFactorize_ReconstructsOriginal(t *testing.T) {
	testCases := []struct {
		name string
		data [][]float64
	}{
		{"square 2x2", [][]float64{{4, 1}, {2, 3}}},
		{"square 3x3", [][]float64{{12, -51, 4}, {6, 167, -68}, {-4, 24, -41}}},
		{"tall 3x2", [][]float64{{1, 2}, {3, 4}, {5, 6}}},
		{"single element", [][]float64{{7}}},
		{"with negatives and zeros", [][]float64{{0, -3}, {-5, 0}}},
	}

	svc := NewService()

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			original := mustMatrix(t, tc.data)

			result, err := svc.Factorize(original)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			rows, cols := original.Rows(), original.Cols()

			// Full QR: Q is m x m, R is m x n.
			if result.Q.Rows() != rows || result.Q.Cols() != rows {
				t.Errorf("Q dimensions: expected %dx%d, got %dx%d",
					rows, rows, result.Q.Rows(), result.Q.Cols())
			}
			if result.R.Rows() != rows || result.R.Cols() != cols {
				t.Errorf("R dimensions: expected %dx%d, got %dx%d",
					rows, cols, result.R.Rows(), result.R.Cols())
			}

			assertProductEquals(t, result.Q, result.R, tc.data)
			assertUpperTriangular(t, result.R)
			assertOrthonormal(t, result.Q)
		})
	}
}

// assertProductEquals verifies Q*R == expected within floating-point tolerance.
//
// Note the use of a tolerance rather than ==. Comparing floats for exact equality
// after a matrix decomposition is a classic bug: rounding in the Householder
// reflections means results are correct to ~1e-15, not bit-identical.
func assertProductEquals(t *testing.T, q, r domain.Matrix, expected [][]float64) {
	t.Helper()
	const tolerance = 1e-9

	qd, rd := q.Data(), r.Data()

	for i := range expected {
		for j := range expected[i] {
			var sum float64
			for k := 0; k < q.Cols(); k++ {
				sum += qd[i][k] * rd[k][j]
			}
			if math.Abs(sum-expected[i][j]) > tolerance {
				t.Errorf("(Q*R)[%d][%d] = %v, expected %v", i, j, sum, expected[i][j])
			}
		}
	}
}

// assertUpperTriangular verifies every entry below the main diagonal is ~zero.
func assertUpperTriangular(t *testing.T, r domain.Matrix) {
	t.Helper()
	const tolerance = 1e-9

	for i, row := range r.Data() {
		for j, v := range row {
			if j < i && math.Abs(v) > tolerance {
				t.Errorf("R is not upper-triangular: R[%d][%d] = %v, expected ~0", i, j, v)
			}
		}
	}
}

// assertOrthonormal verifies Qᵀ*Q == I, the defining property of Q.
func assertOrthonormal(t *testing.T, q domain.Matrix) {
	t.Helper()
	const tolerance = 1e-9

	d := q.Data()
	n := q.Cols()

	for i := range n {
		for j := range n {
			var dot float64
			for k := 0; k < q.Rows(); k++ {
				dot += d[k][i] * d[k][j]
			}
			expected := 0.0
			if i == j {
				expected = 1.0
			}
			if math.Abs(dot-expected) > tolerance {
				t.Errorf("Q is not orthonormal: (Q^T*Q)[%d][%d] = %v, expected %v",
					i, j, dot, expected)
			}
		}
	}
}
