// Package rk talks to MonsGeek/Akko RongYuan (RY5088/YC3121) keyboards.
//
// Protocol reference:
// 64-byte HID feature report on the vendor interface (usage page 0xFFFF, usage 0x02).
// Frame: [cmd, data..., checksum]; Bit7 checksum: sum bytes 0..6, store 255-(sum&0xFF) at byte 7.
// LED commands use Bit8: sum bytes 0..7, checksum at byte 8.

package rk

import (
	"bytes"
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
	cmdGetFeature = 0xE6
	cmdGetMag     = 0xE5
	cmdSetMag     = 0x65
)

const (
	subPressTravel = 0x00
	matrixKeys     = 128
	magPageKeys    = 32
	magSettle      = 250 * time.Millisecond
	magWriteGap    = 30 * time.Millisecond
)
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
	Brightness byte
	Dazzle     bool
	R, G, B    byte
}

func ioc(dir, nr byte, size int) uintptr {
	return uintptr(dir)<<30 | uintptr(size)<<16 | uintptr('H')<<8 | uintptr(nr)
}

var (
	iocRdescSize   = ioc(2, 0x01, 4)
	iocRdesc       = ioc(2, 0x02, 4+4096)
	iocSetFeat     = ioc(3, 0x06, reportSize)
	iocGetFeat     = ioc(3, 0x07, reportSize)
	iocGetFeatLong = ioc(3, 0x07, reportSize+1)
	iocRawInfo     = ioc(2, 0x03, 8)
)

type Keyboard struct {
	f   *os.File
	pid uint16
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
			info := make([]byte, 8) // HIDIOCGRAWINFO: bustype(4), vendor(2), product(2)
			if err := ioctl(f.Fd(), iocRawInfo, info); err != nil {
				f.Close()
				return nil, fmt.Errorf("reading device info for %s: %w", path, err)
			}
			return &Keyboard{f: f, pid: binary.LittleEndian.Uint16(info[4:6])}, nil
		}
		f.Close()
	}
	return nil, errors.New("no RongYuan vendor config interface found (is the udev rule set?)")
}

func (k *Keyboard) Close() error {
	return k.f.Close()
}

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

// Firmware without per-key magnetism support answers GET_MULTI_MAGNETISM
// with the request frame itself, so an exact echo means unsupported.
func (k *Keyboard) queryPage(cmd byte, data []byte) ([]byte, error) {
	frame := buildFrame(cmd, data, false)
	for range 5 {
		if err := k.send(cmd, data, false); err != nil {
			return nil, err
		}
		time.Sleep(10 * time.Millisecond)
		resp := make([]byte, reportSize+1)
		if err := ioctl(k.f.Fd(), iocGetFeatLong, resp); err != nil {
			continue
		}
		if bytes.Equal(resp[1:], frame) {
			return nil, errors.New("firmware does not support per-key actuation (vendor web app requires firmware version 512+; update the keyboard firmware)")
		}
		return resp[1:], nil
	}
	return nil, fmt.Errorf("keyboard did not answer to command 0x%02X", cmd)
}

// PrecisionFactor returns raw travel values per mm: 10, 100, 200, or 1000.
// YiChip boards always use 0.1mm steps; RY5088 boards ask GET_FEATURE_LIST
// (feature byte 0 = 0.01mm, 1 = 0.005mm, 2 = 0.001mm) and fall back to
// firmware version thresholds.
func (k *Keyboard) PrecisionFactor() (int, error) {
	if k.yiChip() {
		return 10, nil
	}
	if resp, err := k.query(cmdGetFeature, nil, false); err == nil && resp[2] == 0xAA {
		switch resp[3] {
		case 0:
			return 100, nil
		case 1:
			return 200, nil
		case 2:
			return 1000, nil
		}
	}
	_, ver, err := k.Probe()
	if err != nil {
		return 0, err
	}
	switch {
	case ver >= 1280: // v500
		return 200, nil
	case ver >= 768: // v300
		return 100, nil
	}
	return 10, nil
}

func (k *Keyboard) yiChip() bool { return k.pid&0xFF00 == 0x4000 }

// RY5088 stores them directly. Firmware 0 means "no switch" on both,
// so the shift must not touch it: ui value 1 is unreachable on YiChip
// (setting it reads back as 0 and fails the readback check).
func (k *Keyboard) uiToFirmware(ui uint16) uint16 {
	if k.yiChip() && ui > 0 {
		return ui - 1
	}
	return ui
}

func (k *Keyboard) firmwareToUI(raw uint16) uint16 {
	if k.yiChip() && raw > 0 {
		return raw + 1
	}
	return raw
}

// GetActuation reads the press travel (actuation point) of every matrix
// position, in raw units (mm * PrecisionFactor). Positions without a switch
// read 0.
func (k *Keyboard) GetActuation() ([]uint16, error) {
	vals := make([]uint16, 0, matrixKeys)
	for page := range matrixKeys / magPageKeys {
		resp, err := k.queryPage(cmdGetMag, []byte{subPressTravel, 1, byte(page)})
		if err != nil {
			return nil, err
		}
		for i := 0; i < reportSize; i += 2 {
			vals = append(vals, k.firmwareToUI(binary.LittleEndian.Uint16(resp[i:])))
		}
	}
	return vals, nil
}

// SetActuation sets one key's actuation point in raw units (mm * PrecisionFactor).
func (k *Keyboard) SetActuation(key int, raw uint16) error {
	if key < 0 || key >= matrixKeys {
		return fmt.Errorf("key %d out of range 0..%d", key, matrixKeys-1)
	}
	fw := k.uiToFirmware(raw)
	// checksum slot at data[6] sits between header and payload
	data := []byte{subPressTravel, 0, byte(key), 1, 0, 0, 0, byte(fw), byte(fw >> 8)}
	if err := k.send(cmdSetMag, data, false); err != nil {
		return err
	}
	// commit=1 saves to flash; the firmware needs ~200ms before its magnetism
	// reads are trustworthy again.
	time.Sleep(magSettle)
	for range 5 {
		cur, err := k.GetActuation()
		if err != nil {
			return err
		}
		if cur[key] == raw {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("actuation change did not take effect (readback mismatch)")
}

// SetActuationAll sets every populated key's actuation point in raw units
// (mm * PrecisionFactor) and returns the number of keys written.
func (k *Keyboard) SetActuationAll(raw uint16) (int, error) {
	cur, err := k.GetActuation()
	if err != nil {
		return 0, err
	}
	fw := k.uiToFirmware(raw)
	image := make([]byte, matrixKeys*2)
	n := 0
	for i, v := range cur {
		if v == 0 {
			continue
		}
		n++
		binary.LittleEndian.PutUint16(image[i*2:], fw)
	}
	if n == 0 {
		return 0, errors.New("no keys found (empty magnetism table)")
	}
	const payloadSize = 56
	for off, page := 0, 0; off < len(image); page++ {
		chunk := image[off:min(off+payloadSize, len(image))]
		off += payloadSize
		commit := byte(0)
		gap := magWriteGap
		if off >= len(image) {
			commit, gap = 1, magSettle
		}
		data := append([]byte{subPressTravel, 1, byte(page), commit, 0, 0, 0}, chunk...)
		if err := k.send(cmdSetMag, data, false); err != nil {
			return 0, err
		}
		time.Sleep(gap)
	}
	for range 5 {
		now, err := k.GetActuation()
		if err != nil {
			return 0, err
		}
		ok := true
		for i, v := range now {
			if cur[i] != 0 && v != raw {
				ok = false
				break
			}
		}
		if ok {
			return n, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return 0, errors.New("actuation change did not take effect (readback mismatch)")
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
