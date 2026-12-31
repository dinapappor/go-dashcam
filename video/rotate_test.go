package video

import (
	"image"
	"slices"
	"testing"
)

func rotateTestFrame(width, height, padding int, ratio image.YCbCrSubsampleRatio) *image.YCbCr {
	chromaWidth := (width + 1) / 2
	chromaHeight := height
	if ratio == image.YCbCrSubsampleRatio420 {
		chromaHeight = (height + 1) / 2
	}
	plane := func(planeWidth, planeHeight, seed int) []byte {
		stride := planeWidth + padding
		data := make([]byte, stride*planeHeight)
		for i := range data {
			data[i] = 255
			if i%stride < planeWidth {
				data[i] = byte((i*7 + seed) % 251)
			}
		}
		return data
	}
	return &image.YCbCr{
		Y:              plane(width, height, 0),
		Cb:             plane(chromaWidth, chromaHeight, 85),
		Cr:             plane(chromaWidth, chromaHeight, 170),
		YStride:        width + padding,
		CStride:        chromaWidth + padding,
		Rect:           image.Rect(0, 0, width, height),
		SubsampleRatio: ratio,
	}
}

func TestRotate180(t *testing.T) {
	tests := []struct {
		name                string
		frame               image.YCbCr
		wantY, wantB, wantR []byte
	}{
		{
			name: "420",
			frame: image.YCbCr{
				Y:  []byte{1, 2, 3, 4, 5, 6, 7, 8},
				Cb: []byte{11, 12}, Cr: []byte{21, 22},
				YStride: 4, CStride: 2,
				Rect: image.Rect(0, 0, 4, 2), SubsampleRatio: image.YCbCrSubsampleRatio420,
			},
			wantY: []byte{8, 7, 6, 5, 4, 3, 2, 1},
			wantB: []byte{12, 11},
			wantR: []byte{22, 21},
		},
		{
			name: "422",
			frame: image.YCbCr{
				Y:  []byte{1, 2, 3, 4, 5, 6, 7, 8},
				Cb: []byte{11, 12, 13, 14}, Cr: []byte{21, 22, 23, 24},
				YStride: 4, CStride: 2,
				Rect: image.Rect(0, 0, 4, 2), SubsampleRatio: image.YCbCrSubsampleRatio422,
			},
			wantY: []byte{8, 7, 6, 5, 4, 3, 2, 1},
			wantB: []byte{14, 13, 12, 11},
			wantR: []byte{24, 23, 22, 21},
		},
		{
			name: "odd height turns the middle row too",
			frame: image.YCbCr{
				Y:  []byte{1, 2, 3, 4, 5, 6},
				Cb: []byte{11, 12}, Cr: []byte{21, 22},
				YStride: 2, CStride: 1,
				Rect: image.Rect(0, 0, 2, 3), SubsampleRatio: image.YCbCrSubsampleRatio420,
			},
			wantY: []byte{6, 5, 4, 3, 2, 1},
			wantB: []byte{12, 11},
			wantR: []byte{22, 21},
		},
		{
			name: "padding stays where it was",
			frame: image.YCbCr{
				Y:  []byte{1, 2, 98, 99, 3, 4, 96, 97},
				Cb: []byte{11, 95}, Cr: []byte{21, 94},
				YStride: 4, CStride: 2,
				Rect: image.Rect(0, 0, 2, 2), SubsampleRatio: image.YCbCrSubsampleRatio420,
			},
			wantY: []byte{4, 3, 98, 99, 2, 1, 96, 97},
			wantB: []byte{11, 95},
			wantR: []byte{21, 94},
		},
		{
			name: "last row has no padding",
			frame: image.YCbCr{
				Y:  []byte{1, 2, 99, 3, 4},
				Cb: []byte{11}, Cr: []byte{21},
				YStride: 3, CStride: 2,
				Rect: image.Rect(0, 0, 2, 2), SubsampleRatio: image.YCbCrSubsampleRatio420,
			},
			wantY: []byte{4, 3, 99, 2, 1},
			wantB: []byte{11},
			wantR: []byte{21},
		},
		{
			name: "bytes after the picture stay",
			frame: image.YCbCr{
				Y:  []byte{1, 2, 3, 4, 90, 91},
				Cb: []byte{11, 92}, Cr: []byte{21, 93},
				YStride: 2, CStride: 1,
				Rect: image.Rect(0, 0, 2, 2), SubsampleRatio: image.YCbCrSubsampleRatio420,
			},
			wantY: []byte{4, 3, 2, 1, 90, 91},
			wantB: []byte{11, 92},
			wantR: []byte{21, 93},
		},
		{
			name:  "empty frame",
			frame: image.YCbCr{SubsampleRatio: image.YCbCrSubsampleRatio420},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Rotate180(&tt.frame)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(tt.frame.Y, tt.wantY) {
				t.Errorf("Y = %v, want %v", tt.frame.Y, tt.wantY)
			}
			if !slices.Equal(tt.frame.Cb, tt.wantB) {
				t.Errorf("Cb = %v, want %v", tt.frame.Cb, tt.wantB)
			}
			if !slices.Equal(tt.frame.Cr, tt.wantR) {
				t.Errorf("Cr = %v, want %v", tt.frame.Cr, tt.wantR)
			}
		})
	}
}

func TestRotate180Sizes(t *testing.T) {
	for _, ratio := range []image.YCbCrSubsampleRatio{
		image.YCbCrSubsampleRatio420,
		image.YCbCrSubsampleRatio422,
	} {
		for _, padding := range []int{0, 5} {
			for width := 1; width <= 40; width++ {
				for height := 1; height <= 5; height++ {
					frame := rotateTestFrame(width, height, padding, ratio)
					original := rotateTestFrame(width, height, padding, ratio)

					err := Rotate180(frame)
					if err != nil {
						t.Fatal(err)
					}
					for y := range height {
						for x := range width {
							got := frame.YCbCrAt(x, y).Y
							want := original.YCbCrAt(width-1-x, height-1-y).Y
							if got != want {
								t.Fatalf("%v %dx%d padding %d: Y at (%d,%d) = %d, want %d", ratio, width, height, padding, x, y, got, want)
							}
						}
					}
					chromaWidth := (width + 1) / 2
					chromaHeight := len(frame.Cb) / frame.CStride
					for y := range chromaHeight {
						for x := range chromaWidth {
							at := y*frame.CStride + x
							from := (chromaHeight-1-y)*frame.CStride + chromaWidth - 1 - x
							if frame.Cb[at] != original.Cb[from] || frame.Cr[at] != original.Cr[from] {
								t.Fatalf("%v %dx%d padding %d: wrong colour at (%d,%d)", ratio, width, height, padding, x, y)
							}
						}
					}

					err = Rotate180(frame)
					if err != nil {
						t.Fatal(err)
					}
					if !slices.Equal(frame.Y, original.Y) || !slices.Equal(frame.Cb, original.Cb) || !slices.Equal(frame.Cr, original.Cr) {
						t.Fatalf("%v %dx%d padding %d: rotating twice did not restore the frame", ratio, width, height, padding)
					}
				}
			}
		}
	}
}

func TestRotate180UnsupportedRatio(t *testing.T) {
	for _, ratio := range []image.YCbCrSubsampleRatio{
		image.YCbCrSubsampleRatio444,
		image.YCbCrSubsampleRatio440,
		image.YCbCrSubsampleRatio411,
		image.YCbCrSubsampleRatio410,
	} {
		t.Run(ratio.String(), func(t *testing.T) {
			frame := image.NewYCbCr(image.Rect(0, 0, 4, 4), ratio)
			for i := range frame.Y {
				frame.Y[i] = byte(i)
			}
			want := slices.Clone(frame.Y)

			err := Rotate180(frame)
			if err == nil {
				t.Fatal("Rotate180() = nil, want an error")
			}
			if !slices.Equal(frame.Y, want) {
				t.Error("Rotate180 changed the frame despite the error")
			}
		})
	}
}

func TestRotate180DoesNotAllocate(t *testing.T) {
	frame := rotateTestFrame(64, 48, 0, image.YCbCrSubsampleRatio420)
	allocs := testing.AllocsPerRun(100, func() {
		err := Rotate180(frame)
		if err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Errorf("Rotate180 made %v allocations per frame, want 0", allocs)
	}
}

func BenchmarkRotate180(b *testing.B) {
	frame := rotateTestFrame(1920, 1080, 0, image.YCbCrSubsampleRatio420)
	b.SetBytes(int64(len(frame.Y) + len(frame.Cb) + len(frame.Cr)))
	b.ReportAllocs()
	for b.Loop() {
		err := Rotate180(frame)
		if err != nil {
			b.Fatal(err)
		}
	}
}
