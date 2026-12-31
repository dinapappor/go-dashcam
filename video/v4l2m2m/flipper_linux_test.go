package v4l2m2m

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func validFlipperConfig(device string) FlipperConfig {
	return FlipperConfig{Device: device, Width: 1920, Height: 1080, Stride: 1920, OutputBuffers: 4}
}

func regularFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "regular")
	err := os.WriteFile(path, nil, 0600)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func newFileFlipper(t *testing.T) *Flipper {
	t.Helper()
	fd, err := syscall.Open(regularFile(t), syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := &Flipper{device: device{fd: fd, inputSlots: 1}, inputSize: 100}
	t.Cleanup(func() {
		if f.fd != -1 {
			f.Close()
		}
	})
	return f
}

func TestOpenFlipperRejectsInvalidConfig(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*FlipperConfig)
	}{
		{"zero width", func(c *FlipperConfig) { c.Width = 0 }},
		{"zero height", func(c *FlipperConfig) { c.Height = 0 }},
		{"stride below width", func(c *FlipperConfig) { c.Stride = c.Width - 1 }},
		{"zero output buffers", func(c *FlipperConfig) { c.OutputBuffers = 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validFlipperConfig(filepath.Join(t.TempDir(), "never-opened"))
			tt.modify(&cfg)
			f, err := OpenFlipper(cfg)
			if err == nil {
				t.Fatal("expected error")
			}
			if errors.Is(err, os.ErrNotExist) {
				t.Errorf("config should be rejected before opening the device, got %v", err)
			}
			if f != nil {
				t.Error("expected nil flipper")
			}
		})
	}
}

func TestOpenFlipperBadDevice(t *testing.T) {
	tests := []struct {
		name string
		path string
		want error
	}{
		{"missing", filepath.Join(t.TempDir(), "missing"), os.ErrNotExist},
		{"regular file", regularFile(t), syscall.ENOTTY},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := OpenFlipper(validFlipperConfig(tt.path))
			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if f != nil {
				t.Error("expected nil flipper")
			}
		})
	}
}

func TestFindFlipDeviceNone(t *testing.T) {
	tests := []struct {
		name  string
		paths []string
	}{
		{"no paths", nil},
		{"missing", []string{filepath.Join(t.TempDir(), "missing")}},
		{"regular file", []string{regularFile(t)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, err := FindFlipDevice(tt.paths)
			if err == nil || path != "" {
				t.Errorf("FindFlipDevice() = %q, %v, want an error", path, err)
			}
		})
	}
}

func TestFlipNotV4L2Device(t *testing.T) {
	_, err := newFileFlipper(t).Flip(10, 100)
	if !errors.Is(err, syscall.ENOTTY) {
		t.Errorf("expected ENOTTY, got %v", err)
	}
}

func TestFlipShortBuffer(t *testing.T) {
	_, err := newFileFlipper(t).Flip(10, 99)
	if err == nil || errors.Is(err, syscall.ENOTTY) {
		t.Errorf("expected size error before ioctl, got %v", err)
	}
}

func TestFlipperRequeueOutOfRange(t *testing.T) {
	err := newFileFlipper(t).Requeue(0)
	if err == nil || errors.Is(err, syscall.ENOTTY) {
		t.Errorf("expected range error before ioctl, got %v", err)
	}
}

func TestFlipperClose(t *testing.T) {
	f := newFileFlipper(t)
	export, err := syscall.Dup(f.fd)
	if err != nil {
		t.Fatal(err)
	}
	f.exports = []int{export}

	err = f.Close()
	if err != nil {
		t.Fatalf("first close: %v", err)
	}
	var stat syscall.Stat_t
	if err := syscall.Fstat(export, &stat); !errors.Is(err, syscall.EBADF) {
		t.Errorf("export is still open: %v", err)
	}
	if err := f.Close(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("expected os.ErrClosed, got %v", err)
	}
}

func TestHardwareFlip(t *testing.T) {
	device := os.Getenv("DASHCAM_FLIP_DEVICE")
	if device == "" {
		t.Skip("set DASHCAM_FLIP_DEVICE (for example /dev/video12) to run")
	}
	found, err := FindFlipDevice([]string{device})
	if err != nil || found != device {
		t.Fatalf("FindFlipDevice() = %q, %v", found, err)
	}

	const width, height = 1920, 1080
	source, err := OpenFlipper(validFlipperConfig(device))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	f, err := OpenFlipper(validFlipperConfig(device))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	planes := []struct {
		name                  string
		offset, width, height int
	}{
		{"Y", 0, width, height},
		{"Cb", width * height, width / 2, height / 2},
		{"Cr", width * height * 5 / 4, width / 2, height / 2},
	}
	frame := make([]byte, width*height*3/2)
	for i, p := range planes {
		for y := range p.height {
			for x := range p.width {
				frame[p.offset+y*p.width+x] = byte(255 * (x*(i+1) + y*2) / (p.width*(i+1) + p.height*2))
			}
		}
	}
	copy(source.Data(0), frame)

	const rounds = 60
	start := time.Now()
	for round := range rounds {
		slot, err := f.Flip(source.ExportFd(0), uint32(len(source.Data(0))))
		if err != nil {
			t.Fatalf("flip %d: %v", round, err)
		}
		if round == rounds-1 {
			t.Logf("average flip: %v", time.Since(start)/rounds)
			got := make([]byte, len(frame))
			copy(got, f.Data(slot))
			for _, p := range planes {
				worst := 0
				size := p.width * p.height
				for i := range size {
					diff := int(got[p.offset+i]) - int(frame[p.offset+size-1-i])
					worst = max(worst, diff, -diff)
				}
				t.Logf("%s: largest difference %d", p.name, worst)
				if worst > 2 {
					t.Errorf("%s is not the source turned 180 degrees, off by up to %d", p.name, worst)
				}
			}
		}
		if err := f.Requeue(slot); err != nil {
			t.Fatal(err)
		}
	}
}
