package audio

// Because I can't myself
import (
	"math"
)

func GainValue(percent int, min int64, max int64) int64 {
	if percent < 0 {
		return min
	}

	if percent > 100 {
		return max
	}

	steps := float64(max - min)
	position := steps * float64(percent) / 100

	return min + int64(math.Round(position))
}
