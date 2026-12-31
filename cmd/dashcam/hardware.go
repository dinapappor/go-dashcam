package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/dinapappor/go-dashcam/camera/v4l2"
	"github.com/dinapappor/go-dashcam/overlay"
	"github.com/dinapappor/go-dashcam/video"
	"github.com/dinapappor/go-dashcam/video/v4l2m2m"
)

func recordHardware(ctx context.Context, device *v4l2.Device, flipper *v4l2m2m.Flipper, hwEncoder *v4l2m2m.Encoder, encoder *video.Encoder, format v4l2.V4L2Format, titleGray *image.Gray, titleAlpha *image.Alpha, bar *atomic.Pointer[barImage]) error {
	slots := len(device.Buffers())
	if flipper != nil {
		slots = flipper.Buffers()
	}
	held := make([]v4l2.Frame, slots)
	inFlight := make([]bool, slots)
	inFlightCount := 0

	pump := func() error {
		for {
			slot, ok, err := hwEncoder.DequeueInput()
			if !ok && err == nil {
				break
			}
			if !ok {
				return err
			}
			if int(slot) >= len(inFlight) || !inFlight[slot] {
				return fmt.Errorf("encoder returned slot %d that was not in flight", slot)
			}
			if err != nil {
				log.Printf("Encoder input: %v", err)
			}
			inFlight[slot] = false
			inFlightCount--
			if flipper != nil {
				err = flipper.Requeue(slot)
			} else {
				err = device.Requeue(held[slot])
			}
			if err != nil {
				return err
			}
		}
		for {
			_, ok, err := hwEncoder.DequeueOutput(encoder)
			if err != nil {
				return err
			}
			if !ok {
				break
			}
		}
		return nil
	}

	stride := int(format.PixFormat.Bytesperline)
	width := int(format.PixFormat.Width)
	height := int(format.PixFormat.Height)
	const rw = v4l2.DmaBufSyncRead | v4l2.DmaBufSyncWrite

	var scratch []byte
	blendRows := func(data []byte, gray *image.Gray, alpha *image.Alpha, offsetY int) {
		rows := min(gray.Bounds().Dy(), height-offsetY)
		if offsetY < 0 || rows <= 0 {
			return
		}
		region := data[offsetY*stride : (offsetY+rows)*stride]
		scratch = append(scratch[:0], region...)
		overlay.BlendOverlay(scratch, stride, width, rows, gray, alpha, 0, 0)
		copy(region, scratch)
	}

	for ctx.Err() == nil {
		err := pump()
		if err != nil {
			return fmt.Errorf("hardware encoder: %w", err)
		}
		if inFlightCount == len(held) {
			time.Sleep(time.Millisecond)
			continue
		}

		frame, err := device.NextFrame(ctx)
		if errors.Is(err, context.Canceled) {
			break
		}
		if err != nil {
			return fmt.Errorf("unable to get frame: %w", err)
		}
		if uint32(len(frame.Data)) < format.PixFormat.Sizeimage {
			err = device.Requeue(frame)
			if err != nil {
				return fmt.Errorf("could not requeue the buffer: %w", err)
			}
			continue
		}

		exportFd, err := device.ExportFd(frame)
		if err != nil {
			return fmt.Errorf("no export fd: %w", err)
		}

		data := frame.Data
		slot := frame.Index()
		length := uint32(len(device.Buffers()[slot]))

		if flipper != nil {
			flipped, flipErr := flipper.Flip(exportFd, length)
			err = device.Requeue(frame)
			if err != nil {
				return fmt.Errorf("could not requeue the buffer: %w", err)
			}
			if errors.Is(flipErr, v4l2m2m.ErrBufferError) {
				log.Printf("Skipping frame: %v", flipErr)
				continue
			}
			if flipErr != nil {
				return fmt.Errorf("could not flip frame: %w", flipErr)
			}
			slot = flipped
			data = flipper.Data(slot)
			exportFd = flipper.ExportFd(slot)
			length = uint32(len(data))
		}

		err = v4l2.SyncBuffer(exportFd, v4l2.DmaBufSyncStart|rw)
		if err != nil {
			return fmt.Errorf("sync start: %w", err)
		}

		// Dashcam title
		blendRows(data, titleGray, titleAlpha, 0)

		// Load bottom bar from atomic pointer
		b := bar.Load()
		blendRows(data, b.gray, b.alpha, height-b.gray.Bounds().Dy())

		err = v4l2.SyncBuffer(exportFd, v4l2.DmaBufSyncEnd|rw)
		if err != nil {
			return fmt.Errorf("sync end: %w", err)
		}

		err = hwEncoder.QueueInput(slot, exportFd, length, hwEncoder.SizeImage(), frame.Timestamp())
		if err != nil {
			return fmt.Errorf("queue to encoder: %w", err)
		}
		held[slot] = frame
		inFlight[slot] = true
		inFlightCount++
	}

	deadline := time.Now().Add(2 * time.Second)
	lastOutputs := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		err := pump()
		if err != nil {
			return fmt.Errorf("hardware encoder drain: %w", err)
		}
		if inFlightCount == 0 && time.Now().After(lastOutputs) {
			break
		}
		if inFlightCount > 0 {
			lastOutputs = time.Now().Add(200 * time.Millisecond)
		}
		time.Sleep(time.Millisecond)
	}
	if inFlightCount > 0 {
		return fmt.Errorf("hardware encoder still held %d frames at shutdown", inFlightCount)
	}
	return nil
}

func openFlipper(format v4l2.V4L2Format) (*v4l2m2m.Flipper, error) {
	paths, err := filepath.Glob("/dev/video*")
	if err != nil {
		return nil, err
	}
	path, err := v4l2m2m.FindFlipDevice(paths)
	if err != nil {
		return nil, err
	}
	return v4l2m2m.OpenFlipper(v4l2m2m.FlipperConfig{
		Device:        path,
		Width:         format.PixFormat.Width,
		Height:        format.PixFormat.Height,
		Stride:        format.PixFormat.Bytesperline,
		OutputBuffers: 4,
	})
}
