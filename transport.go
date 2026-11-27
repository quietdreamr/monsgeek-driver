// PoC transport for MonsGeek/Akko RongYuan (RY5088/YC3121) keyboards.
//
// Protocol reference:
// 64-byte HID feature report on the vendor interface (usage page 0xFFFF, usage 0x02).
// Frame: [cmd, data..., checksum]; Bit7 checksum: sum bytes 0..6, store 255-(sum&0xFF) at byte 7.
// LED commands use Bit8: sum bytes 0..7, checksum at byte 8.

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	reportSize    = 64
	cmdGetUsbVer  = 0x8F
	cmdGetLed     = 0x87
	cmdSetLed     = 0x07
	speedMax      = 4
	brightnessMax = 4
	dazzleOn      = 7
	dazzleOff     = 8
)

func ioc(dir, nr byte, size int) uintptr {
	return uintptr(dir)<<30 | uintptr(size)<<16 | uintptr('H')<<8 | uintptr(nr)
}

var (
	iocRdescSize = ioc(2, 0x01, 4)
	iocRdesc     = ioc(2, 0x02, 4+4096)
	iocSetFeat   = ioc(3, 0x06, reportSize)
	iocGetFeat   = ioc(3, 0x07, reportSize)
)

type keyboard struct {
	f *os.File
}

func ioctl(fd, req uintptr, buf []byte) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return errno
	}
	return nil
}

func reportDescriptor(fd uintptr) ([]byte, error) {
	sizeBuf := make([]byte, 4)
	if err := ioctl(fd, iocRdescSize, sizeBuf); err != nil {
		return nil, err
	}
	buf := make([]byte, 4+4096)
	copy(buf, sizeBuf)
	if err := ioctl(fd, iocRdesc, buf); err != nil {
		return nil, err
	}
	return buf[4 : 4+binary.LittleEndian.Uint32(buf)], nil
}

// Vendor config interface: Usage Page 0xFFFF (or 0xFF00), Usage 0x02, 64-byte feature report.
func isVendorConfig(desc []byte) bool {
	return len(desc) >= 5 &&
		desc[0] == 0x06 && desc[2] == 0xFF && desc[3] == 0x09 && desc[4] == 0x02 &&
		(desc[1] == 0xFF || desc[1] == 0x00)
}

func openKeyboard() (*keyboard, error) {
	for i := 0; ; i++ {
		path := fmt.Sprintf("/dev/hidraw%d", i)
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			if i > 128 {
				break
			}
			continue
		}
		desc, err := reportDescriptor(f.Fd())
		if err == nil && isVendorConfig(desc) {
			return &keyboard{f}, nil
		}
		f.Close()
	}
	return nil, errors.New("no RongYuan vendor config interface found (is the udev rule set?)")
}

// buildFrame makes a 64-byte report: cmd, data, checksum.
func buildFrame(cmd byte, data []byte, bit8 bool) []byte {
	buf := make([]byte, reportSize)
	buf[0] = cmd
	copy(buf[1:], data)
	n := 7
	if bit8 {
		n = 8
	}
	sum := 0
	for i := 0; i < n; i++ {
		sum += int(buf[i])
	}
	buf[n] = byte(255 - sum&0xFF)
	return buf
}

func (k *keyboard) send(cmd byte, data []byte, bit8 bool) error {
	return ioctl(k.f.Fd(), iocSetFeat, buildFrame(cmd, data, bit8))
}

func (k *keyboard) query(cmd byte, data []byte, bit8 bool) ([]byte, error) {
	for attempt := 0; attempt < 5; attempt++ {
		if err := k.send(cmd, data, bit8); err != nil {
			return nil, err
		}
		time.Sleep(10 * time.Millisecond)
		resp := make([]byte, reportSize)
		if err := ioctl(k.f.Fd(), iocGetFeat, resp); err != nil {
			continue
		}
		// The firmware prefixes its response with one 0x00 byte: payload starts at 1.
		if resp[1] == cmd {
			return resp, nil
		}
	}
	return nil, fmt.Errorf("keyboard did not answer to command 0x%02X", cmd)
}

func (k *keyboard) probe() (id uint32, version uint16, err error) {
	resp, err := k.query(cmdGetUsbVer, nil, false)
	if err != nil {
		return 0, 0, err
	}
	return binary.LittleEndian.Uint32(resp[2:6]), binary.LittleEndian.Uint16(resp[8:10]), nil
}
