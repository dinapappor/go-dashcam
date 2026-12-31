package main

import (
	"image"
	"slices"
	"testing"
)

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
