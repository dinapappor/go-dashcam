package v4l2m2m

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const flipTimeout = time.Second

type FlipperConfig struct {
	Device        string
	Width         uint32
	Height        uint32
	Stride        uint32
	OutputBuffers uint32
}

type Flipper struct {
	device
	inputSize uint32
	exports   []int
}

func FindFlipDevice(paths []string) (string, error) {
	for _, path := range paths {
		if canFlip(path) {
			return path, nil
		}
	}
	return "", errors.New("no video device that can flip frames")
}

func canFlip(path string) bool {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer syscall.Close(fd)

	d := device{fd: fd}
	if d.checkMemoryToMemory() != nil {
		return false
	}
	for _, id := range []uint32{cidHFlip, cidVFlip} {
		query := queryControl{ID: id}
		if ioctl(fd, vidiocQueryCtrl, unsafe.Pointer(&query)) != nil {
			return false
		}
	}
	return true
}

func validateFlipperConfig(cfg FlipperConfig) error {
	if cfg.Width == 0 || cfg.Height == 0 {
		return fmt.Errorf("invalid size %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.Stride < cfg.Width {
		return fmt.Errorf("stride %d is smaller than width %d", cfg.Stride, cfg.Width)
	}
	if cfg.OutputBuffers == 0 {
		return errors.New("output buffers must be positive")
	}
	return nil
}

func OpenFlipper(cfg FlipperConfig) (*Flipper, error) {
	if err := validateFlipperConfig(cfg); err != nil {
		return nil, fmt.Errorf("invalid flipper config: %w", err)
	}

	fd, err := syscall.Open(cfg.Device, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open flipper %s: %w", cfg.Device, err)
	}

	f := &Flipper{device: device{fd: fd}}
	if err := f.setup(cfg); err != nil {
		return nil, errors.Join(fmt.Errorf("set up flipper: %w", err), f.Close())
	}
	return f, nil
}

func (f *Flipper) setup(cfg FlipperConfig) error {
	if err := f.checkMemoryToMemory(); err != nil {
		return err
	}
	if err := f.setControl(cidHFlip, 1); err != nil {
		return err
	}
	if err := f.setControl(cidVFlip, 1); err != nil {
		return err
	}

	input, err := f.setFormat(bufTypeOutputMplane, cfg)
	if err != nil {
		return fmt.Errorf("input format: %w", err)
	}
	f.inputSize = input.PlaneFmt[0].SizeImage

	if _, err := f.setFormat(bufTypeCaptureMplane, cfg); err != nil {
		return fmt.Errorf("output format: %w", err)
	}

	if err := f.requestInputs(1); err != nil {
		return err
	}
	if err := f.requestOutputs(cfg.OutputBuffers); err != nil {
		return err
	}
	if err := f.exportOutputs(); err != nil {
		return err
	}
	return f.start()
}

func (f *Flipper) setFormat(bufType uint32, cfg FlipperConfig) (pixFormatMplane, error) {
	wanted := format{Type: bufType}
	wanted.Pix.Width = cfg.Width
	wanted.Pix.Height = cfg.Height
	wanted.Pix.PixelFormat = pixFmtYUV420
	wanted.Pix.Field = fieldNone
	wanted.Pix.NumPlanes = 1
	wanted.Pix.PlaneFmt[0].BytesPerLine = cfg.Stride
	if err := ioctl(f.fd, vidiocSFmt, unsafe.Pointer(&wanted)); err != nil {
		return pixFormatMplane{}, err
	}
	if err := validateRawFormat(Config{Width: cfg.Width, Height: cfg.Height, Stride: cfg.Stride}, wanted.Pix); err != nil {
		return pixFormatMplane{}, err
	}
	return wanted.Pix, nil
}

func (f *Flipper) exportOutputs() error {
	for index := range f.outputs {
		export := exportBuffer{Type: bufTypeCaptureMplane, Index: uint32(index), Flags: syscall.O_CLOEXEC | syscall.O_RDWR}
		if err := ioctl(f.fd, vidiocExpBuf, unsafe.Pointer(&export)); err != nil {
			return fmt.Errorf("export output buffer %d: %w", index, err)
		}
		f.exports = append(f.exports, int(export.Fd))
	}
	return nil
}

func (f *Flipper) Buffers() int {
	return len(f.outputs)
}

func (f *Flipper) Data(slot uint32) []byte {
	return f.outputs[slot]
}

func (f *Flipper) ExportFd(slot uint32) int {
	return f.exports[slot]
}

func (f *Flipper) Flip(dmabufFd int, length uint32) (uint32, error) {
	if err := f.QueueInput(0, dmabufFd, length, f.inputSize, syscall.Timeval{}); err != nil {
		return 0, err
	}

	var slot uint32
	var inputDone, outputDone bool
	var bufferErr error
	deadline := time.Now().Add(flipTimeout)

	for {
		if !outputDone {
			index, ok, err := f.dequeueOutput()
			if err != nil && !ok {
				return 0, err
			}
			if ok {
				slot = index
				outputDone = true
				bufferErr = errors.Join(bufferErr, err)
			}
		}
		if !inputDone {
			_, ok, err := f.DequeueInput()
			if err != nil && !ok {
				return 0, err
			}
			if ok {
				inputDone = true
				bufferErr = errors.Join(bufferErr, err)
			}
		}
		if inputDone && outputDone {
			break
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("flip took longer than %s: %w", flipTimeout, os.ErrDeadlineExceeded)
		}
		time.Sleep(time.Millisecond)
	}

	if bufferErr != nil {
		if err := f.Requeue(slot); err != nil {
			return 0, err
		}
		return 0, bufferErr
	}
	return slot, nil
}

func (f *Flipper) dequeueOutput() (uint32, bool, error) {
	var p plane
	b := buffer{Type: bufTypeCaptureMplane, Memory: memoryMmap, Length: 1, Planes: &p}
	err := ioctl(f.fd, vidiocDQBuf, unsafe.Pointer(&b))
	if errors.Is(err, syscall.EAGAIN) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("dequeue flipped frame: %w", err)
	}
	if int(b.Index) >= len(f.outputs) {
		return 0, false, fmt.Errorf("flipper returned unknown output buffer %d", b.Index)
	}
	if b.Flags&bufFlagError != 0 {
		return b.Index, true, fmt.Errorf("flipped frame %d: %w", b.Index, ErrBufferError)
	}
	return b.Index, true, nil
}

func (f *Flipper) Requeue(slot uint32) error {
	if int(slot) >= len(f.outputs) {
		return fmt.Errorf("output slot %d out of range (have %d)", slot, len(f.outputs))
	}
	var p plane
	b := buffer{Index: slot, Type: bufTypeCaptureMplane, Memory: memoryMmap, Length: 1, Planes: &p}
	if err := ioctl(f.fd, vidiocQBuf, unsafe.Pointer(&b)); err != nil {
		return fmt.Errorf("requeue output slot %d: %w", slot, err)
	}
	return nil
}

func (f *Flipper) Close() error {
	var closeErr error
	for index, fd := range f.exports {
		if err := syscall.Close(fd); err != nil {
			closeErr = errors.Join(closeErr, fmt.Errorf("close export %d: %w", index, err))
		}
	}
	f.exports = nil
	return errors.Join(closeErr, f.device.Close())
}
