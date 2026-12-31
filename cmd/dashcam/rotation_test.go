package main

import (
	"image"
	"slices"
	"testing"
)

func TestRotateYU12(t *testing.T) {
	tests := []struct {
		name     string
		rotation int
		data     []byte
		stride   uint32
		want     []byte
		wantErr  bool
	}{
		{
			name:   "0 leaves the frame alone",
			data:   []byte{1, 2, 3, 4, 5, 6, 7, 8, 11, 12, 21, 22},
			stride: 4,
			want:   []byte{1, 2, 3, 4, 5, 6, 7, 8, 11, 12, 21, 22},
		},
		{
			name:     "180 turns every plane",
			rotation: 180,
			data:     []byte{1, 2, 3, 4, 5, 6, 7, 8, 11, 12, 21, 22},
			stride:   4,
			want:     []byte{8, 7, 6, 5, 4, 3, 2, 1, 12, 11, 22, 21},
		},
		{
			name:     "180 keeps padding and trailing bytes",
			rotation: 180,
			data:     []byte{1, 2, 3, 4, 90, 91, 5, 6, 7, 8, 92, 93, 11, 12, 94, 21, 22, 95, 96},
			stride:   6,
			want:     []byte{8, 7, 6, 5, 90, 91, 4, 3, 2, 1, 92, 93, 12, 11, 94, 22, 21, 95, 96},
		},
		{
			name:     "short buffer",
			rotation: 180,
			data:     []byte{1, 2, 3},
			stride:   4,
			want:     []byte{1, 2, 3},
			wantErr:  true,
		},
		{
			name:     "unsupported rotation",
			rotation: 90,
			data:     []byte{1, 2, 3, 4, 5, 6, 7, 8, 11, 12, 21, 22},
			stride:   4,
			want:     []byte{1, 2, 3, 4, 5, 6, 7, 8, 11, 12, 21, 22},
			wantErr:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := rotateYU12(tt.data, yu12Format(4, 2, tt.stride), tt.rotation)
			if (err != nil) != tt.wantErr {
				t.Fatalf("rotateYU12() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !slices.Equal(tt.data, tt.want) {
				t.Errorf("data = %v, want %v", tt.data, tt.want)
			}
		})
	}
}

func TestRotateImage(t *testing.T) {
	tests := []struct {
		name     string
		rotation int
		want     []byte
		wantErr  bool
	}{
		{name: "0", rotation: 0, want: []byte{1, 2, 3, 4}},
		{name: "180", rotation: 180, want: []byte{4, 3, 2, 1}},
		{name: "90", rotation: 90, want: []byte{1, 2, 3, 4}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			frame := image.NewYCbCr(image.Rect(0, 0, 2, 2), image.YCbCrSubsampleRatio422)
			copy(frame.Y, []byte{1, 2, 3, 4})

			err := rotateImage(frame, tt.rotation)
			if (err != nil) != tt.wantErr {
				t.Fatalf("rotateImage() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !slices.Equal(frame.Y, tt.want) {
				t.Errorf("Y = %v, want %v", frame.Y, tt.want)
			}
		})
	}
}
