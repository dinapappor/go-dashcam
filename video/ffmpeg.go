package video

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

type Encoder struct {
	pipe             *os.File
	cmd              *exec.Cmd
	writeTimeout     time.Duration
	interruptTimeout time.Duration
	killTimeout      time.Duration
	read             *os.File
	started          bool
	startErr         error
}

func NewEncoder(inputArgs []string, outputArgs []string) (*Encoder, error) {
	encoder := Encoder{}

	// Set encoder timeout by default
	encoder.writeTimeout = 10 * time.Second
	encoder.interruptTimeout = 2 * time.Second
	encoder.killTimeout = 5 * time.Second
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("Could not lookup ffmpeg path: %w", err)
	}

	args := []string{"-hide_banner", "-loglevel", "error"}
	args = append(args, inputArgs...)
	args = append(args, "-i", "pipe:0")
	args = append(args, outputArgs...)
	encoder.cmd = exec.Command(
		ffmpeg,
		args...,
	)
	encoder.cmd.Stderr = os.Stderr

	encoder.cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}

	read, write, err := os.Pipe()

	if err != nil {
		return nil, fmt.Errorf("Could not create pipe for ffmpeg: %w", err)
	}

	// Connect ffmpeg to the stdin pipe
	encoder.cmd.Stdin = read

	// This is what we write to
	encoder.pipe = write
	encoder.read = read

	// When we start dashcam on Raspberry PIs we do
	// it with LD_PRELOAD to get libcamera
	// to expose the cameras as v4l2 devices.
	// This unfortunately gets passed onto ffmpeg which
	// gives weird logging but can have unforseen consequences
	// hence we need to filter it out here.
	var ffmpegEnv []string

	for _, line := range os.Environ() {
		if !strings.HasPrefix(line, "LD_PRELOAD=") {
			ffmpegEnv = append(ffmpegEnv, line)
		}
	}

	encoder.cmd.Env = ffmpegEnv
	//err = encoder.cmd.Start()
	//f err != nil {
	//	read.Close()
	//	encoder.pipe.Close()
	//	return nil, fmt.Errorf("Unable to start encoder: %w", err)
	//}

	return &encoder, nil
}

func (e *Encoder) Close() error {
	var closeErr error
	err := e.pipe.Close()

	if err != nil {
		closeErr = errors.Join(closeErr, err)
	}

	if !e.started {
		e.read.Close()
		return closeErr
	}
	if e.startErr != nil {
		return closeErr
	}

	var interrupted atomic.Bool

	sigIntTimer := time.AfterFunc(e.interruptTimeout, func() {
		interrupted.Store(true)
		_ = e.cmd.Process.Signal(os.Interrupt)
	})

	defer sigIntTimer.Stop()

	// Forcefully kill ffmpeg if e.cmd.Wait() doesn't
	// return in time
	timer := time.AfterFunc(e.killTimeout, func() {
		_ = e.cmd.Process.Kill()
	})

	// This happens only when timer ended
	defer timer.Stop()

	if waitErr := e.cmd.Wait(); waitErr != nil {
		var exitErr *exec.ExitError
		if !(interrupted.Load() && errors.As(waitErr, &exitErr) && exitErr.ExitCode() == 255) {
			closeErr = errors.Join(closeErr, waitErr)
		}
	}

	return closeErr

}

func (e *Encoder) WriteFrame(data []byte) error {

	if !e.started {
		e.started = true
		e.startErr = e.cmd.Start()
		e.read.Close()
	}
	if e.startErr != nil {
		return fmt.Errorf("Unable to start encoder: %w", e.startErr)
	}

	// if we fail to return within 10 seconds that
	// probably means ffmpeg stalled
	err := e.pipe.SetWriteDeadline(time.Now().Add(e.writeTimeout))

	if err != nil {
		return fmt.Errorf("Unable to set write deadline: %w", err)
	}

	written, err := e.pipe.Write(data)

	if err != nil {
		return fmt.Errorf("Unable to write data to ffmpeg: %w", err)
	}

	if written != len(data) {
		return fmt.Errorf("Incomplete frame write: %d (written) of %d (intended)", written, len(data))
	}
	return nil
}

func (e *Encoder) Write(data []byte) (int, error) {
	err := e.WriteFrame(data)

	if err != nil {
		return 0, fmt.Errorf("Could not Write data with WriteFrame: %w", err)
	}
	return len(data), nil
}
