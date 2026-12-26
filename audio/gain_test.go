package audio

import "testing"

func TestGainValue(t *testing.T) {
	tests := []struct {
		name    string
		percent int
		min     int64
		max     int64
		want    int64
	}{
		{name: "zero is the lowest step", percent: 0, min: 0, max: 16, want: 0},
		{name: "100 is the highest step", percent: 100, min: 0, max: 16, want: 16},
		{name: "75 percent of the C-Media mic", percent: 75, min: 0, max: 16, want: 12},
		{name: "rounds up to the nearest step", percent: 10, min: 0, max: 16, want: 2},
		{name: "rounds down to the nearest step", percent: 20, min: 0, max: 16, want: 3},
		{name: "range that starts above zero", percent: 50, min: 10, max: 30, want: 20},
		{name: "range that starts below zero", percent: 25, min: -100, max: 100, want: -50},
		{name: "range below zero", percent: 10, min: -20, max: -10, want: -19},
		{name: "only one step", percent: 60, min: 5, max: 5, want: 5},
		{name: "percent below zero is the lowest step", percent: -10, min: 2, max: 16, want: 2},
		{name: "percent above 100 is the highest step", percent: 150, min: 2, max: 16, want: 16},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GainValue(tt.percent, tt.min, tt.max); got != tt.want {
				t.Errorf("GainValue(%d, %d, %d) = %d, want %d", tt.percent, tt.min, tt.max, got, tt.want)
			}
		})
	}
}
