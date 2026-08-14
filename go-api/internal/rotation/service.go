// Package rotation provides 90° matrix rotation (pure array transform).
package rotation

import (
	"github.com/kevincalle/itsg-challenge/go-api/internal/domain"
)

type Direction string

const (
	Clockwise        Direction = "clockwise"
	CounterClockwise Direction = "counterclockwise"
)

type Result struct {
	Rotated   domain.Matrix
	Direction Direction
}

type Service struct{}

func NewService() *Service { return &Service{} }

// Rotate 90° in the specified direction. m×n → n×m.
func (s *Service) Rotate(m domain.Matrix, direction Direction) (Result, error) {
	rows, cols := m.Rows(), m.Cols()
	data := m.Data()

	rotated := make([][]float64, cols)
	for i := range cols {
		rotated[i] = make([]float64, rows)
	}

	if direction == Clockwise {
		for i := range rows {
			for j := range cols {
				rotated[j][rows-1-i] = data[i][j]
			}
		}
	} else {
		for i := range rows {
			for j := range cols {
				rotated[cols-1-j][i] = data[i][j]
			}
		}
	}

	matrix, err := domain.NewMatrix(rotated, max(rows, cols))
	if err != nil {
		return Result{}, err
	}

	return Result{Rotated: matrix, Direction: direction}, nil
}