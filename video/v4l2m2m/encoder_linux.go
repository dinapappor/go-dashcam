package v4l2m2m

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"unsafe"
)

var ErrBufferError = errors.New("driver flagged buffer as damaged")

type Config struct {
	Device           string
	Width            uint32
	Height           uint32
	Stride           uint32
	FrameRate        uint32
	Bitrate          int32
	KeyframeInterval int32
	InputSlots       uint32
	OutputBuffers    uint32
}

type Encoder struct {
	device
	sizeImage uint32
}

func validateConfig(cfg Config) error {
	if cfg.Width == 0 || cfg.Height == 0 {
		return fmt.Errorf("invalid size %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.Stride < cfg.Width {
		return fmt.Errorf("stride %d is smaller than width %d", cfg.Stride, cfg.Width)
	}
	if cfg.FrameRate == 0 {
		return errors.New("frame rate must be positive")
	}
	if cfg.Bitrate <= 0 {
		return errors.New("bitrate must be positive")
	}
	if cfg.KeyframeInterval < 0 {
		return errors.New("keyframe interval must not be negative")
	}
	if cfg.InputSlots == 0 || cfg.OutputBuffers == 0 {
		return errors.New("input slots and output buffers must be positive")
	}
	return nil
}

func Open(cfg Config) (*Encoder, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, fmt.Errorf("invalid encoder config: %w", err)
	}

	fd, err := syscall.Open(cfg.Device, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open encoder %s: %w", cfg.Device, err)
	}

	e := &Encoder{device: device{fd: fd}}
	if err := e.setup(cfg); err != nil {
		return nil, errors.Join(err, e.Close())
	}
	return e, nil
}

func (e *Encoder) setup(cfg Config) error {
	if err := e.checkMemoryToMemory(); err != nil {
		return err
	}

	if err := e.setControl(cidBitrate, cfg.Bitrate); err != nil {
		return err
	}
	if err := e.setControl(cidRepeatSeqHeader, 1); err != nil {
		return err
	}
	if cfg.KeyframeInterval > 0 {
		if err := e.setControl(cidH264IPeriod, cfg.KeyframeInterval); err != nil {
			return err
		}
	}

	raw := format{Type: bufTypeOutputMplane}
	raw.Pix.Width = cfg.Width
	raw.Pix.Height = cfg.Height
	raw.Pix.PixelFormat = pixFmtYUV420
	raw.Pix.Field = fieldNone
	raw.Pix.NumPlanes = 1
	raw.Pix.PlaneFmt[0].BytesPerLine = cfg.Stride
	if err := ioctl(e.fd, vidiocSFmt, unsafe.Pointer(&raw)); err != nil {
		return fmt.Errorf("set encoder input format: %w", err)
	}
	if err := validateRawFormat(cfg, raw.Pix); err != nil {
		return err
	}
	e.sizeImage = raw.Pix.PlaneFmt[0].SizeImage

	compressed := format{Type: bufTypeCaptureMplane}
	compressed.Pix.Width = cfg.Width
	compressed.Pix.Height = cfg.Height
	compressed.Pix.PixelFormat = pixFmtH264
	compressed.Pix.NumPlanes = 1
	compressed.Pix.PlaneFmt[0].SizeImage = 512 << 10
	if err := ioctl(e.fd, vidiocSFmt, unsafe.Pointer(&compressed)); err != nil {
		return fmt.Errorf("set encoder H264 format: %w", err)
	}
	if compressed.Pix.PixelFormat != pixFmtH264 {
		return fmt.Errorf("encoder substituted output format %#x", compressed.Pix.PixelFormat)
	}

	rate := outputStreamParm{Type: bufTypeOutputMplane, Numerator: 1, Denominator: cfg.FrameRate}
	if err := ioctl(e.fd, vidiocSParm, unsafe.Pointer(&rate)); err != nil {
		return fmt.Errorf("set encoder frame rate: %w", err)
	}

	if err := e.requestInputs(cfg.InputSlots); err != nil {
		return err
	}
	if err := e.requestOutputs(cfg.OutputBuffers); err != nil {
		return err
	}
	return e.start()
}

func validateRawFormat(cfg Config, got pixFormatMplane) error {
	if got.PixelFormat != pixFmtYUV420 {
		return fmt.Errorf("encoder substituted input format %#x", got.PixelFormat)
	}
	if got.NumPlanes != 1 {
		return fmt.Errorf("encoder wants %d input planes, need 1", got.NumPlanes)
	}
	if got.Width != cfg.Width || got.Height != cfg.Height {
		return fmt.Errorf("encoder input size %dx%d, need %dx%d", got.Width, got.Height, cfg.Width, cfg.Height)
	}
	if got.PlaneFmt[0].BytesPerLine != cfg.Stride {
		return fmt.Errorf("encoder input stride %d, need %d", got.PlaneFmt[0].BytesPerLine, cfg.Stride)
	}
	return nil
}

func (e *Encoder) SizeImage() uint32 {
	return e.sizeImage
}

func (e *Encoder) DequeueOutput(w io.Writer) (int, bool, error) {
	var p plane
	b := buffer{Type: bufTypeCaptureMplane, Memory: memoryMmap, Length: 1, Planes: &p}
	err := ioctl(e.fd, vidiocDQBuf, unsafe.Pointer(&b))
	if errors.Is(err, syscall.EAGAIN) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("dequeue encoder output: %w", err)
	}
	if int(b.Index) >= len(e.outputs) {
		return 0, true, fmt.Errorf("encoder returned unknown output buffer %d", b.Index)
	}

	var written int
	var resultErr error
	data := e.outputs[b.Index]
	switch {
	case b.Flags&bufFlagError != 0:
		resultErr = fmt.Errorf("encoder output buffer %d: %w", b.Index, ErrBufferError)
	case int(p.BytesUsed) > len(data) || p.DataOffset > p.BytesUsed:
		resultErr = fmt.Errorf("encoder output buffer %d has invalid size %d offset %d", b.Index, p.BytesUsed, p.DataOffset)
	default:
		written, resultErr = w.Write(data[p.DataOffset:p.BytesUsed])
		if resultErr != nil {
			resultErr = fmt.Errorf("write encoded data: %w", resultErr)
		}
	}

	p.BytesUsed = 0
	p.DataOffset = 0
	b.Flags = 0
	if err := ioctl(e.fd, vidiocQBuf, unsafe.Pointer(&b)); err != nil {
		resultErr = errors.Join(resultErr, fmt.Errorf("requeue encoder output buffer %d: %w", b.Index, err))
	}
	return written, true, resultErr
}

func ContainsPicture(data []byte) bool {
	for i := 0; i+3 < len(data); i++ {
		if data[i] == 0 && data[i+1] == 0 && data[i+2] == 1 {
			nalType := data[i+3] & 31
			if nalType == 1 || nalType == 5 {
				return true
			}
		}
	}
	return false
}
