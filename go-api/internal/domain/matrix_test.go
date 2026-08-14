package domain

import (
	"errors"
	"math"
	"testing"

	"github.com/kevincalle/itsg-challenge/go-api/internal/apperr"
)

const testMaxDim = 100

func TestNewMatrix_ValidInput(t *testing.T) {
	testCases := []struct {
		name         string
		data         [][]float64
		expectedRows int
		expectedCols int
	}{
		{"1x1", [][]float64{{1}}, 1, 1},
		{"2x2", [][]float64{{1, 2}, {3, 4}}, 2, 2},
		{"wide 2x3", [][]float64{{1, 2, 3}, {4, 5, 6}}, 2, 3},
		{"tall 3x2", [][]float64{{1, 2}, {3, 4}, {5, 6}}, 3, 2},
		{"zeros are valid", [][]float64{{0, 0}, {0, 0}}, 2, 2},
		{"negatives are valid", [][]float64{{-1.5, -2.5}}, 1, 2},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := NewMatrix(tc.data, testMaxDim)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if m.Rows() != tc.expectedRows {
				t.Errorf("Rows() = %d, want %d", m.Rows(), tc.expectedRows)
			}
			if m.Cols() != tc.expectedCols {
				t.Errorf("Cols() = %d, want %d", m.Cols(), tc.expectedCols)
			}
		})
	}
}

// TestNewMatrix_Rejects covers the full set of invalid-input rules the challenge
// calls out: empty, non-rectangular, NaN and Infinity.
func TestNewMatrix_Rejects(t *testing.T) {
	testCases := []struct {
		name          string
		data          [][]float64
		expectedField string
	}{
		{
			name:          "nil matrix",
			data:          nil,
			expectedField: "matrix",
		},
		{
			name:          "empty matrix",
			data:          [][]float64{},
			expectedField: "matrix",
		},
		{
			name:          "empty first row",
			data:          [][]float64{{}},
			expectedField: "matrix[0]",
		},
		{
			name:          "ragged: short row",
			data:          [][]float64{{1, 2, 3}, {4, 5}},
			expectedField: "matrix[1]",
		},
		{
			name:          "ragged: long row",
			data:          [][]float64{{1, 2}, {3, 4, 5}},
			expectedField: "matrix[1]",
		},
		{
			name:          "NaN value",
			data:          [][]float64{{1, math.NaN()}, {3, 4}},
			expectedField: "matrix[0][1]",
		},
		{
			name:          "positive infinity",
			data:          [][]float64{{1, 2}, {math.Inf(1), 4}},
			expectedField: "matrix[1][0]",
		},
		{
			name:          "negative infinity",
			data:          [][]float64{{math.Inf(-1)}},
			expectedField: "matrix[0][0]",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewMatrix(tc.data, testMaxDim)
			if err == nil {
				t.Fatal("expected a validation error, got nil")
			}

			var appErr *apperr.Error
			if !errors.As(err, &appErr) {
				t.Fatalf("expected *apperr.Error, got %T", err)
			}
			if appErr.Code != apperr.CodeValidation {
				t.Errorf("Code = %q, want %q", appErr.Code, apperr.CodeValidation)
			}

			if !hasField(appErr.Details, tc.expectedField) {
				t.Errorf("expected a detail for field %q, got details: %+v",
					tc.expectedField, appErr.Details)
			}
		})
	}
}

// TestNewMatrix_ReportsAllInvalidCells verifies we accumulate errors rather than
// bailing on the first. This is what lets the UI highlight every bad cell at once.
func TestNewMatrix_ReportsAllInvalidCells(t *testing.T) {
	data := [][]float64{
		{math.NaN(), 2},
		{3, math.Inf(1)},
	}

	_, err := NewMatrix(data, testMaxDim)
	if err == nil {
		t.Fatal("expected a validation error, got nil")
	}

	var appErr *apperr.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *apperr.Error, got %T", err)
	}
	if len(appErr.Details) != 2 {
		t.Fatalf("expected 2 field errors, got %d: %+v", len(appErr.Details), appErr.Details)
	}
	for _, field := range []string{"matrix[0][0]", "matrix[1][1]"} {
		if !hasField(appErr.Details, field) {
			t.Errorf("missing detail for %q; got %+v", field, appErr.Details)
		}
	}
}

func TestNewMatrix_EnforcesMaxDimension(t *testing.T) {
	const maxDim = 3

	// 4x1 exceeds the row limit.
	tooManyRows := make([][]float64, 4)
	for i := range tooManyRows {
		tooManyRows[i] = []float64{1}
	}

	if _, err := NewMatrix(tooManyRows, maxDim); err == nil {
		t.Error("expected an error when rows exceed maxDimension, got nil")
	}

	// 1x4 exceeds the column limit.
	if _, err := NewMatrix([][]float64{{1, 2, 3, 4}}, maxDim); err == nil {
		t.Error("expected an error when columns exceed maxDimension, got nil")
	}

	// Exactly at the limit must be accepted (boundary, not off-by-one).
	atLimit := [][]float64{{1, 2, 3}, {4, 5, 6}, {7, 8, 9}}
	if _, err := NewMatrix(atLimit, maxDim); err != nil {
		t.Errorf("expected a %dx%d matrix to be accepted at the limit, got %v", maxDim, maxDim, err)
	}
}

// TestMatrix_IsImmutable guards the core invariant of this type.
//
// If either of these assertions fails, the "validated" guarantee is a lie: a
// caller could smuggle a NaN into an already-constructed Matrix.
func TestMatrix_IsImmutable(t *testing.T) {
	t.Run("mutating the input does not affect the matrix", func(t *testing.T) {
		input := [][]float64{{1, 2}, {3, 4}}

		m, err := NewMatrix(input, testMaxDim)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		input[0][0] = math.NaN()

		if got := m.Data()[0][0]; got != 1 {
			t.Errorf("matrix was mutated via its input slice: Data()[0][0] = %v, want 1", got)
		}
	})

	t.Run("mutating the returned data does not affect the matrix", func(t *testing.T) {
		m, err := NewMatrix([][]float64{{1, 2}, {3, 4}}, testMaxDim)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		snapshot := m.Data()
		snapshot[0][0] = math.NaN()

		if got := m.Data()[0][0]; got != 1 {
			t.Errorf("matrix was mutated via Data(): Data()[0][0] = %v, want 1", got)
		}
	})
}

func hasField(details []apperr.FieldError, field string) bool {
	for _, d := range details {
		if d.Field == field {
			return true
		}
	}
	return false
}
