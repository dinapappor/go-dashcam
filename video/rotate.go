package video

import (
	"encoding/binary"
	"fmt"
	"image"
	"math/bits"
	"slices"
)

func Rotate180(frame *image.YCbCr) error {
	width := frame.Rect.Dx()
	height := frame.Rect.Dy()
	chromaWidth := (width + 1) / 2
	chromaHeight := height

	switch frame.SubsampleRatio {
	case image.YCbCrSubsampleRatio422:
	case image.YCbCrSubsampleRatio420:
		chromaHeight = (height + 1) / 2
	default:
		return fmt.Errorf("unsupported subsample ratio: %v", frame.SubsampleRatio)
	}

	rotatePlane(frame.Y, frame.YStride, width, height)
	rotatePlane(frame.Cb, frame.CStride, chromaWidth, chromaHeight)
	rotatePlane(frame.Cr, frame.CStride, chromaWidth, chromaHeight)

	return nil
}

func rotatePlane(plane []byte, stride int, width int, height int) {
	top := 0
	bottom := height - 1

	for top < bottom {
		topStart := top * stride
		bottomStart := bottom * stride
		swapRowsReversed(plane[topStart:topStart+width], plane[bottomStart:bottomStart+width])
		top++
		bottom--
	}

	if top == bottom {
		start := top * stride
		slices.Reverse(plane[start : start+width])
	}
}

func swapRowsReversed(top []byte, bottom []byte) {
	for len(top) >= 8 && len(bottom) >= 8 {
		end := len(bottom) - 8
		left := binary.LittleEndian.Uint64(top)
		right := binary.LittleEndian.Uint64(bottom[end:])
		binary.LittleEndian.PutUint64(top, bits.ReverseBytes64(right))
		binary.LittleEndian.PutUint64(bottom[end:], bits.ReverseBytes64(left))
		top = top[8:]
		bottom = bottom[:end]
	}

	for i := range top {
		j := len(bottom) - 1 - i
		top[i], bottom[j] = bottom[j], top[i]
	}
}
