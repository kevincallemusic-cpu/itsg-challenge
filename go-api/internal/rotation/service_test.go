package rotation

import (
	"testing"

	"github.com/kevincalle/itsg-challenge/go-api/internal/domain"
)

const testMaxDim = 100

func mustMatrix(t *testing.T, data [][]float64) domain.Matrix {
	t.Helper()
	m, err := domain.NewMatrix(data, testMaxDim)
	if err != nil {
		t.Fatalf("invalid test fixture: %v", err)
	}
	return m
}

func TestRotate_Clockwise(t *testing.T) {
	svc := NewService()

	testCases := []struct {
		name     string
		input    [][]float64
		expected [][]float64
	}{
		{
			name:     "2x2",
			input:    [][]float64{{1, 2}, {3, 4}},
			expected: [][]float64{{3, 1}, {4, 2}},
		},
		{
			name:     "3x3",
			input:    [][]float64{{1, 2, 3}, {4, 5, 6}, {7, 8, 9}},
			expected: [][]float64{{7, 4, 1}, {8, 5, 2}, {9, 6, 3}},
		},
		{
			name:     "2x3 becomes 3x2",
			input:    [][]float64{{1, 2, 3}, {4, 5, 6}},
			expected: [][]float64{{4, 1}, {5, 2}, {6, 3}},
		},
		{
			name:     "1x3 becomes 3x1",
			input:    [][]float64{{1, 2, 3}},
			expected: [][]float64{{1}, {2}, {3}},
		},
		{
			name:     "single element",
			input:    [][]float64{{7}},
			expected: [][]float64{{7}},
		},
		{
			name:     "with negatives and zeros",
			input:    [][]float64{{-1, 0}, {5, -3}},
			expected: [][]float64{{5, -1}, {-3, 0}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			m := mustMatrix(t, tc.input)
			result, err := svc.Rotate(m, Clockwise)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if result.Direction != Clockwise {
				t.Errorf("Direction = %q, want %q", result.Direction, Clockwise)
			}

			got := result.Rotated.Data()
			if len(got) != len(tc.expected) {
				t.Fatalf("rows: got %d, want %d", len(got), len(tc.expected))
			}
			for i := range tc.expected {
				for j := range tc.expected[i] {
					if got[i][j] != tc.expected[i][j] {
						t.Errorf("[%d][%d] = %v, want %v", i, j, got[i][j], tc.expected[i][j])
					}
				}
			}
		})
	}
}

func TestRotate_CounterClockwise(t *testing.T) {
	svc := NewService()

	testCases := []struct {
		name     string
		input    [][]float64
		expected [][]float64
	}{
		{
			name:     "2x2",
			input:    [][]float64{{1, 2}, {3, 4}},
			expected: [][]float64{{2, 4}, {1, 3}},
		},
		{
			name:     "3x3",
			input:    [][]float64{{1, 2, 3}, {4, 5, 6}, {7, 8, 9}},
			expected: [][]float64{{3, 6, 9}, {2, 5, 8}, {1, 4, 7}},
		},
		{
			name:     "2x3 becomes 3x2",
			input:    [][]float64{{1, 2, 3}, {4, 5, 6}},
			expected: [][]float64{{3, 6}, {2, 5}, {1, 4}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			m := mustMatrix(t, tc.input)
			result, err := svc.Rotate(m, CounterClockwise)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if result.Direction != CounterClockwise {
				t.Errorf("Direction = %q, want %q", result.Direction, CounterClockwise)
			}

			got := result.Rotated.Data()
			for i := range tc.expected {
				for j := range tc.expected[i] {
					if got[i][j] != tc.expected[i][j] {
						t.Errorf("[%d][%d] = %v, want %v", i, j, got[i][j], tc.expected[i][j])
					}
				}
			}
		})
	}
}

// TestRotate_FourRotationsIsIdentity is the property that matters.
//
// Four 90° rotations in the same direction must return the original matrix.
// This is a stronger test than hard-coded expected values because it verifies
// the algorithm is consistent across all four quadrants.
func TestRotate_FourRotationsIsIdentity(t *testing.T) {
	svc := NewService()

	inputs := [][][]float64{
		{{1, 2}, {3, 4}},
		{{1, 2, 3}, {4, 5, 6}},
		{{1}, {2}, {3}},
		{{5}},
		{{-1, 0, 2}, {3, -4, 0}},
	}

	for _, input := range inputs {
		m := mustMatrix(t, input)

		for _, dir := range []Direction{Clockwise, CounterClockwise} {
			current := m
			for range 4 {
				result, err := svc.Rotate(current, dir)
				if err != nil {
					t.Fatalf("rotation %q failed on step: %v", dir, err)
				}
				current = result.Rotated
			}

			got := current.Data()
			for i := range input {
				for j := range input[i] {
					if got[i][j] != input[i][j] {
						t.Errorf("four %q rotations: [%d][%d] = %v, want %v",
							dir, i, j, got[i][j], input[i][j])
					}
				}
			}
		}
	}
}

// TestRotate_DimensionsSwap verifies the shape transformation.
func TestRotate_DimensionsSwap(t *testing.T) {
	svc := NewService()

	m := mustMatrix(t, [][]float64{{1, 2, 3, 4}, {5, 6, 7, 8}}) // 2x4

	for _, dir := range []Direction{Clockwise, CounterClockwise} {
		result, err := svc.Rotate(m, dir)
		if err != nil {
			t.Fatalf("unexpected error for %q: %v", dir, err)
		}

		if result.Rotated.Rows() != 4 || result.Rotated.Cols() != 2 {
			t.Errorf("%q: dimensions = %dx%d, want 4x2",
				dir, result.Rotated.Rows(), result.Rotated.Cols())
		}
	}
}