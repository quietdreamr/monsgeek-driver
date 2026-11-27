// Package rk talks to MonsGeek/Akko RongYuan (RY5088/YC3121) keyboards.
//
// Protocol reference:
// 64-byte HID feature report on the vendor interface (usage page 0xFFFF, usage 0x02).
// Frame: [cmd, data..., checksum]; Bit7 checksum: sum bytes 0..6, store 255-(sum&0xFF) at byte 7.
// LED commands use Bit8: sum bytes 0..7, checksum at byte 8.

package rk

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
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

// SpeedMax and BrightnessMax are the protocol's upper bounds (0..4).
const (
	SpeedMax      = speedMax
	BrightnessMax = brightnessMax
)

var LedModes = []string{
	"off", "constant", "breathing", "neon", "wave", "ripple", "raindrop", "snake",
	"reactive", "converge", "sine", "kaleidoscope", "linewave", "userpicture", "laser",
	"circlewave", "rainbow", "raindown", "meteor", "reactiveoff", "musicpatterns",
	"screensync", "musicbars", "train", "fireworks", "perkey",
}

type LEDParams struct {
	Mode       byte
	Speed      byte // 0 = slow, 4 = fast
	Brightness byte // 0..4
	Dazzle     bool
	R, G, B    byte
}

func ioc(dir, nr byte, size int) uintptr {
	return uintptr(dir)<<30 | uintptr(size)<<16 | uintptr('H')<<8 | uintptr(nr)
}

var (
	iocRdescSize = ioc(2, 0x01, 4)
	iocRdesc     = ioc(2, 0x02, 4+4096)
	iocSetFeat   = ioc(3, 0x06, reportSize)
	iocGetFeat   = ioc(3, 0x07, reportSize)
)

type Keyboard struct {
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

// Open finds the keyboard's vendor config interface among the hidraw devices.
func Open() (*Keyboard, error) {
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
			return &Keyboard{f}, nil
		}
		f.Close()
	}
	return nil, errors.New("no RongYuan vendor config interface found (is the udev rule set?)")
}

func (k *Keyboard) Close() error {
	return k.f.Close()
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

func (k *Keyboard) send(cmd byte, data []byte, bit8 bool) error {
	return ioctl(k.f.Fd(), iocSetFeat, buildFrame(cmd, data, bit8))
}

func (k *Keyboard) query(cmd byte, data []byte, bit8 bool) ([]byte, error) {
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

// Probe returns the device id and firmware version.
func (k *Keyboard) Probe() (id uint32, version uint16, err error) {
	resp, err := k.query(cmdGetUsbVer, nil, false)
	if err != nil {
		return 0, 0, err
	}
	return binary.LittleEndian.Uint32(resp[2:6]), binary.LittleEndian.Uint16(resp[8:10]), nil
}

func (k *Keyboard) GetLED() (*LEDParams, error) {
	resp, err := k.query(cmdGetLed, nil, false)
	if err != nil {
		return nil, err
	}
	p := &LEDParams{
		Mode:       resp[2],
		Speed:      speedMax - min(resp[3], speedMax),
		Brightness: resp[4],
		Dazzle:     resp[5]&0x0F == dazzleOn,
		R:          resp[6],
		G:          resp[7],
		B:          resp[8],
	}
	if p.Mode >= byte(len(LedModes)) {
		return nil, fmt.Errorf("unknown LED mode %d", p.Mode)
	}
	return p, nil
}

func (k *Keyboard) SetLED(p *LEDParams) error {
	opt := byte(dazzleOff)
	if p.Dazzle {
		opt = dazzleOn
	}
	data := []byte{p.Mode, speedMax - min(p.Speed, speedMax), min(p.Brightness, brightnessMax), opt, p.R, p.G, p.B}
	if err := k.send(cmdSetLed, data, true); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	// The firmware's GET response can lag one read behind an applied change.
	for range 10 {
		cur, err := k.GetLED()
		if err != nil {
			return err
		}
		if *cur == *p {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("change did not take effect (readback mismatch)")
}

func ParseMode(s string) (byte, error) {
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err == nil && n >= 0 && n < len(LedModes) && strings.TrimSpace(s) == fmt.Sprint(n) {
		return byte(n), nil
	}
	for i, m := range LedModes {
		if m == strings.ToLower(strings.TrimSpace(s)) {
			return byte(i), nil
		}
	}
	return 0, fmt.Errorf("unknown mode %q", s)
}

func ParseColor(s string) (r, g, b byte, err error) {
	s = strings.TrimPrefix(s, "#")
	h, err := hex.DecodeString(s)
	if err != nil || len(h) != 3 {
		return 0, 0, 0, fmt.Errorf("bad color %q, want RRGGBB", s)
	}
	return h[0], h[1], h[2], nil
}
