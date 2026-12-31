package v4l2m2m

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

type device struct {
	fd         int
	inputSlots uint32
	outputs    [][]byte
	inputOn    bool
	captureOn  bool
}

func (d *device) checkMemoryToMemory() error {
	var caps capability
	if err := ioctl(d.fd, vidiocQueryCap, unsafe.Pointer(&caps)); err != nil {
		return fmt.Errorf("query capability: %w", err)
	}
	selected := caps.Capabilities
	if caps.Capabilities&capDeviceCaps != 0 {
		selected = caps.DeviceCaps
	}
	if selected&capVideoM2MMplane == 0 || selected&capStreaming == 0 {
		return fmt.Errorf("device is not a multiplanar streaming memory-to-memory device (caps %#x)", selected)
	}
	return nil
}

func (d *device) setControl(id uint32, value int32) error {
	c := control{ID: id, Value: value}
	if err := ioctl(d.fd, vidiocSCtrl, unsafe.Pointer(&c)); err != nil {
		return fmt.Errorf("set control %#x: %w", id, err)
	}
	return nil
}

func (d *device) requestInputs(count uint32) error {
	request := requestBuffers{Count: count, Type: bufTypeOutputMplane, Memory: memoryDmabuf}
	if err := ioctl(d.fd, vidiocReqBufs, unsafe.Pointer(&request)); err != nil {
		return fmt.Errorf("request DMABUF input slots: %w", err)
	}
	if request.Count < count {
		return fmt.Errorf("device gave %d input slots, need %d", request.Count, count)
	}
	d.inputSlots = count
	return nil
}

func (d *device) requestOutputs(count uint32) error {
	request := requestBuffers{Count: count, Type: bufTypeCaptureMplane, Memory: memoryMmap}
	if err := ioctl(d.fd, vidiocReqBufs, unsafe.Pointer(&request)); err != nil {
		return fmt.Errorf("request output buffers: %w", err)
	}
	if request.Count == 0 {
		return errors.New("device gave no output buffers")
	}

	for index := uint32(0); index < request.Count; index++ {
		var p plane
		b := buffer{Index: index, Type: bufTypeCaptureMplane, Memory: memoryMmap, Length: 1, Planes: &p}
		if err := ioctl(d.fd, vidiocQueryBuf, unsafe.Pointer(&b)); err != nil {
			return fmt.Errorf("query output buffer %d: %w", index, err)
		}
		data, err := syscall.Mmap(d.fd, int64(uint32(p.M)), int(p.Length), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
		if err != nil {
			return fmt.Errorf("map output buffer %d: %w", index, err)
		}
		d.outputs = append(d.outputs, data)
		if err := ioctl(d.fd, vidiocQBuf, unsafe.Pointer(&b)); err != nil {
			return fmt.Errorf("queue output buffer %d: %w", index, err)
		}
	}
	return nil
}

func (d *device) start() error {
	if err := d.streamOn(bufTypeOutputMplane); err != nil {
		return fmt.Errorf("start input: %w", err)
	}
	d.inputOn = true
	if err := d.streamOn(bufTypeCaptureMplane); err != nil {
		return fmt.Errorf("start output: %w", err)
	}
	d.captureOn = true
	return nil
}

func (d *device) streamOn(bufType uint32) error {
	return ioctl(d.fd, vidiocStreamOn, unsafe.Pointer(&bufType))
}

func (d *device) streamOff(bufType uint32) error {
	return ioctl(d.fd, vidiocStreamOff, unsafe.Pointer(&bufType))
}

func (d *device) QueueInput(slot uint32, dmabufFd int, length uint32, bytesUsed uint32, timestamp syscall.Timeval) error {
	if slot >= d.inputSlots {
		return fmt.Errorf("input slot %d out of range (have %d)", slot, d.inputSlots)
	}
	if bytesUsed > length {
		return fmt.Errorf("bytes used %d exceeds buffer length %d", bytesUsed, length)
	}
	p := plane{BytesUsed: bytesUsed, Length: length, M: uint64(uint32(int32(dmabufFd)))}
	b := buffer{
		Index:     slot,
		Type:      bufTypeOutputMplane,
		Memory:    memoryDmabuf,
		Field:     fieldNone,
		Timestamp: timestamp,
		Length:    1,
		Planes:    &p,
	}
	if err := ioctl(d.fd, vidiocQBuf, unsafe.Pointer(&b)); err != nil {
		return fmt.Errorf("queue input slot %d: %w", slot, err)
	}
	return nil
}

func (d *device) DequeueInput() (uint32, bool, error) {
	var p plane
	b := buffer{Type: bufTypeOutputMplane, Memory: memoryDmabuf, Length: 1, Planes: &p}
	err := ioctl(d.fd, vidiocDQBuf, unsafe.Pointer(&b))
	if errors.Is(err, syscall.EAGAIN) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("dequeue input: %w", err)
	}
	if b.Flags&bufFlagError != 0 {
		return b.Index, true, fmt.Errorf("input slot %d: %w", b.Index, ErrBufferError)
	}
	return b.Index, true, nil
}

func (d *device) Close() error {
	if d.fd == -1 {
		return os.ErrClosed
	}
	var closeErr error
	if d.inputOn {
		if err := d.streamOff(bufTypeOutputMplane); err != nil {
			closeErr = errors.Join(closeErr, fmt.Errorf("stop input: %w", err))
		}
		d.inputOn = false
	}
	if d.captureOn {
		if err := d.streamOff(bufTypeCaptureMplane); err != nil {
			closeErr = errors.Join(closeErr, fmt.Errorf("stop output: %w", err))
		}
		d.captureOn = false
	}
	for index, data := range d.outputs {
		if err := syscall.Munmap(data); err != nil {
			closeErr = errors.Join(closeErr, fmt.Errorf("unmap output %d: %w", index, err))
		}
	}
	d.outputs = nil
	if err := syscall.Close(d.fd); err != nil {
		closeErr = errors.Join(closeErr, fmt.Errorf("close device: %w", err))
	}
	d.fd = -1
	return closeErr
}
