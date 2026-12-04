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
	cmdGetUserPic = 0x8C
	cmdSetUserPic = 0x0C
	speedMax      = 4
	brightnessMax = 4
	dazzleOn      = 7
	dazzleOff     = 8
	cmdGetFeature = 0xE6
	cmdGetMag     = 0xE5
	cmdSetMag     = 0x65
)

const (
	subPressTravel    = 0x00
	subLiftTravel     = 0x01
	subRTPress        = 0x02
	subRTLift         = 0x03
	subDKSTravel      = 0x04
	subModTapTime     = 0x05
	subBottomDeadzone = 0x06
	subKeyMode        = 0x07
	subDKSModesSet    = 0x08
	subSnapTap        = 0x09
	subDKSModesGet    = 0x0A
	subTopDeadzone    = 0xFB

	matrixKeys  = 128
	magPageKeys = 32
	magSettle   = 250 * time.Millisecond
	magWriteGap = 30 * time.Millisecond

	rtFlag         = 0x80
	modeNormal     = 0x00
	modeDKS        = 0x02
	modeModTap     = 0x03
	modeToggleHold = 0x04
	modeToggleDots = 0x05
	modeSnapTap    = 0x07
)

// Userpic: per-key RGB stored in flash, 126 matrix positions (21 columns x 6
// rows) with one RGB triple each.
const (
	userPicMode  = 13 // LedModes index of "userpicture"
	userPicKeys  = 126
	userPicSize  = 378
	userPicSlots = 5
)

const (
	SpeedMax       = speedMax
	BrightnessMax  = brightnessMax
	MatrixKeys     = matrixKeys
	RTFlag         = rtFlag
	ModeDKS        = modeDKS
	ModTapStepMs   = 10
	SnapTapUnbound = 0xFF
	UserPicKeys    = userPicKeys
	UserPicSlots   = userPicSlots
)

var LedModes = []string{
	"off", "constant", "breathing", "neon", "wave", "ripple", "raindrop", "snake",
	"reactive", "converge", "sine", "kaleidoscope", "linewave", "userpicture", "laser",
	"circlewave", "rainbow", "raindown", "meteor", "reactiveoff", "musicpatterns",
	"screensync", "musicbars", "train", "fireworks", "perkey",
}

// KeyModes holds the base trigger modes: the low bits of the mode byte.
// RTFlag is orthogonal and combines with any of them.
var KeyModes = []struct {
	Name string
	Code byte
}{
	{"normal", modeNormal},
	{"dks", modeDKS},
	{"modtap", modeModTap},
	{"togglehold", modeToggleHold},
	{"toggledots", modeToggleDots},
	{"snaptap", modeSnapTap},
}

func ParseKeyMode(s string) (byte, error) {
	for _, m := range KeyModes {
		if m.Name == strings.ToLower(strings.TrimSpace(s)) {
			return m.Code, nil
		}
	}
	names := make([]string, len(KeyModes))
	for i, m := range KeyModes {
		names[i] = m.Name
	}
	return 0, fmt.Errorf("unknown trigger mode %q (want: %s)", s, strings.Join(names, ", "))
}

func BaseMode(code byte) byte { return code &^ rtFlag }

func KeyModeName(code byte) string {
	for _, m := range KeyModes {
		if m.Code == BaseMode(code) {
			return m.Name
		}
	}
	return fmt.Sprintf("mode%d", BaseMode(code))
}

type LEDParams struct {
	Mode        byte
	Speed       byte // 0 = slow, 4 = fast
	Brightness  byte
	Dazzle      bool
	R, G, B     byte
	UserPicSlot byte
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
	// NoVerify skips readback verification. Each verified write keeps the
	// controller busy for 100-600ms, which stalls key reporting when the
	// keyboard itself is the input device. Set it for interactive use,
	// where the user sees the applied effect directly.
	NoVerify bool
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
	for range 5 {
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
		Mode:        resp[2],
		Speed:       speedMax - min(resp[3], speedMax),
		Brightness:  resp[4],
		Dazzle:      resp[5]&0x0F == dazzleOn,
		R:           resp[6],
		G:           resp[7],
		B:           resp[8],
		UserPicSlot: resp[5] >> 4,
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
	if p.Mode == userPicMode {
		// Userpicture mode: the option byte carries the slot number in its
		// high nibble, and the vendor driver sends a fixed (0, 200, 200) color.
		p.UserPicSlot = min(p.UserPicSlot, byte(userPicSlots-1))
		p.R, p.G, p.B = 0, 200, 200
		opt = p.UserPicSlot << 4
	}
	data := []byte{p.Mode, speedMax - min(p.Speed, speedMax), min(p.Brightness, brightnessMax), opt, p.R, p.G, p.B}
	if err := k.send(cmdSetLed, data, true); err != nil {
		return err
	}
	if k.NoVerify {
		return nil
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

func (k *Keyboard) checkUserPic(slot int) error {
	if k.yiChip() {
		return errors.New("per-key RGB (userpic) is not available on YiChip boards")
	}
	if slot < 0 || slot >= userPicSlots {
		return fmt.Errorf("userpic slot %d out of range 0..%d", slot, userPicSlots-1)
	}
	return nil
}

// GetUserPic downloads a userpic slot: one RGB triple per matrix position,
// key i at data[3i:3i+3].
func (k *Keyboard) GetUserPic(slot int) ([]byte, error) {
	if err := k.checkUserPic(slot); err != nil {
		return nil, err
	}
	out := make([]byte, 0, userPicSize)
	for block := 0; len(out) < userPicSize; block++ {
		resp, err := k.queryPage(cmdGetUserPic, []byte{byte(slot), 0xFF, byte(block)})
		if err != nil {
			return nil, fmt.Errorf("reading userpic slot %d: %w", slot, err)
		}
		out = append(out, resp...)
	}
	return out[:userPicSize], nil
}

// SetUserPic uploads a userpic slot with the same layout as GetUserPic.
func (k *Keyboard) SetUserPic(slot int, data []byte) error {
	if err := k.checkUserPic(slot); err != nil {
		return err
	}
	if len(data) > userPicSize {
		return fmt.Errorf("userpic data is %d bytes, a slot holds %d", len(data), userPicSize)
	}
	image := make([]byte, userPicSize)
	copy(image, data)
	const pageSize = 56
	pages := (userPicSize + pageSize - 1) / pageSize
	for page := range pages {
		chunk := image[page*pageSize : min((page+1)*pageSize, userPicSize)]
		last := byte(0)
		if page == pages-1 {
			last = 1
		}
		header := []byte{byte(slot), 0xFF, byte(page), byte(len(chunk)), last, 0, 0}
		if err := k.send(cmdSetUserPic, append(header, chunk...), false); err != nil {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return k.readbackRetry(func() (bool, error) {
		now, err := k.GetUserPic(slot)
		if err != nil {
			return false, err
		}
		return bytes.Equal(now, image), nil
	})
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

func (k *Keyboard) getMagU16(sub byte) ([]uint16, error) {
	vals := make([]uint16, 0, matrixKeys)
	for page := range matrixKeys / magPageKeys {
		resp, err := k.queryPage(cmdGetMag, []byte{sub, 1, byte(page)})
		if err != nil {
			return nil, err
		}
		for i := 0; i < reportSize; i += 2 {
			vals = append(vals, k.firmwareToUI(binary.LittleEndian.Uint16(resp[i:])))
		}
	}
	return vals, nil
}

func (k *Keyboard) getMagU8(sub byte) ([]byte, error) {
	return k.getMagBlob(sub, matrixKeys/reportSize)
}

func (k *Keyboard) getMagBlob(sub byte, pages int) ([]byte, error) {
	out := make([]byte, 0, pages*reportSize)
	for page := range pages {
		resp, err := k.queryPage(cmdGetMag, []byte{sub, 1, byte(page)})
		if err != nil {
			return nil, err
		}
		out = append(out, resp...)
	}
	return out, nil
}

func checkKey(key int) error {
	if key < 0 || key >= matrixKeys {
		return fmt.Errorf("key %d out of range 0..%d", key, matrixKeys-1)
	}
	return nil
}

// setMagKey writes one key's payload in the per-key "simple" form; the
// checksum slot at data[6] sits between header and payload. Commit=1 flashes
// the pending writes: callers writing several values put the commit on the
// last one, because every commit costs a magSettle wait.
func (k *Keyboard) setMagKey(sub byte, key int, commit bool, payload []byte) error {
	if err := checkKey(key); err != nil {
		return err
	}
	c := byte(0)
	if commit {
		c = 1
	}
	data := append([]byte{sub, 0, byte(key), c, 0, 0, 0}, payload...)
	if err := k.send(cmdSetMag, data, false); err != nil {
		return err
	}
	// commit=1 saves to flash; the firmware needs ~200ms before its magnetism
	// reads are trustworthy again.
	if commit {
		time.Sleep(magSettle)
	} else {
		time.Sleep(magWriteGap)
	}
	return nil
}

// setMagAll writes a whole-table image in paged form; 56 = 64-byte report
// minus the 8-byte header.
func (k *Keyboard) setMagAll(sub byte, image []byte) error {
	const payloadSize = 56
	for off, page := 0, 0; off < len(image); page++ {
		chunk := image[off:min(off+payloadSize, len(image))]
		off += payloadSize
		commit, gap := byte(0), magWriteGap
		if off >= len(image) {
			commit, gap = 1, magSettle
		}
		data := append([]byte{sub, 1, byte(page), commit, 0, 0, 0}, chunk...)
		if err := k.send(cmdSetMag, data, false); err != nil {
			return err
		}
		time.Sleep(gap)
	}
	return nil
}

func (k *Keyboard) readbackRetry(check func() (bool, error)) error {
	if k.NoVerify {
		return nil
	}
	for range 5 {
		ok, err := check()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("change did not take effect (readback mismatch)")
}

func (k *Keyboard) setTravelKey(sub byte, key int, raw uint16) error {
	if raw == 0 {
		return errors.New("travel 0 marks a position without a switch")
	}
	if err := checkKey(key); err != nil {
		return err
	}
	fw := k.uiToFirmware(raw)
	if err := k.setMagKey(sub, key, true, []byte{byte(fw), byte(fw >> 8)}); err != nil {
		return err
	}
	return k.readbackRetry(func() (bool, error) {
		vals, err := k.getMagU16(sub)
		if err != nil {
			return false, err
		}
		return vals[key] == raw, nil
	})
}

func (k *Keyboard) setTravelAll(sub byte, raw uint16) (int, error) {
	press, err := k.getMagU16(subPressTravel)
	if err != nil {
		return 0, err
	}
	image := make([]byte, matrixKeys*2)
	fw := k.uiToFirmware(raw)
	n := 0
	for i, v := range press {
		if v == 0 {
			continue
		}
		n++
		binary.LittleEndian.PutUint16(image[i*2:], fw)
	}
	if n == 0 {
		return 0, errors.New("no keys found (empty magnetism table)")
	}
	if err := k.setMagAll(sub, image); err != nil {
		return 0, err
	}
	if err := k.readbackRetry(func() (bool, error) {
		now, err := k.getMagU16(sub)
		if err != nil {
			return false, err
		}
		for i, v := range now {
			if press[i] != 0 && v != raw {
				return false, nil
			}
		}
		return true, nil
	}); err != nil {
		return 0, err
	}
	return n, nil
}

// GetActuation reads the press travel (actuation point) of every matrix
// position, in raw units (mm * PrecisionFactor). Positions without a switch
// read 0.
func (k *Keyboard) GetActuation() ([]uint16, error) {
	return k.getMagU16(subPressTravel)
}

// SetActuation sets one key's actuation point in raw units (mm * PrecisionFactor).
func (k *Keyboard) SetActuation(key int, raw uint16) error {
	return k.setTravelKey(subPressTravel, key, raw)
}

// SetActuationAll sets every populated key's actuation point in raw units
// (mm * PrecisionFactor) and returns the number of keys written.
func (k *Keyboard) SetActuationAll(raw uint16) (int, error) {
	return k.setTravelAll(subPressTravel, raw)
}

func (k *Keyboard) SetRelease(key int, raw uint16) error {
	return k.setTravelKey(subLiftTravel, key, raw)
}

func (k *Keyboard) SetReleaseAll(raw uint16) (int, error) {
	return k.setTravelAll(subLiftTravel, raw)
}

func (k *Keyboard) SetRTPress(key int, raw uint16) error {
	return k.setTravelKey(subRTPress, key, raw)
}

func (k *Keyboard) SetRTPressAll(raw uint16) (int, error) {
	return k.setTravelAll(subRTPress, raw)
}

func (k *Keyboard) SetRTLift(key int, raw uint16) error {
	return k.setTravelKey(subRTLift, key, raw)
}

func (k *Keyboard) SetRTLiftAll(raw uint16) (int, error) {
	return k.setTravelAll(subRTLift, raw)
}

// SetBottomDeadzoneAll sets the bottom dead zone for every populated key;
// raw 0 disables it. SetTopDeadzoneAll needs firmware >= 1024.
func (k *Keyboard) SetBottomDeadzoneAll(raw uint16) (int, error) {
	return k.setTravelAll(subBottomDeadzone, raw)
}

func (k *Keyboard) SetTopDeadzoneAll(raw uint16) (int, error) {
	return k.setTravelAll(subTopDeadzone, raw)
}

func (k *Keyboard) writeKeyMode(key int, full byte) error {
	if err := k.setMagKey(subKeyMode, key, true, []byte{full}); err != nil {
		return err
	}
	return k.readbackRetry(func() (bool, error) {
		modes, err := k.getMagU8(subKeyMode)
		if err != nil {
			return false, err
		}
		return modes[key] == full, nil
	})
}

// SetKeyMode sets one key's base trigger mode (see KeyModes), preserving its
// rapid-trigger flag. Leaving snap-tap mode keeps the bind entries: they only
// take effect while the key is in snap-tap mode.
func (k *Keyboard) SetKeyMode(key int, code byte) error {
	if err := checkKey(key); err != nil {
		return err
	}
	modes, err := k.getMagU8(subKeyMode)
	if err != nil {
		return err
	}
	return k.writeKeyMode(key, (modes[key]&rtFlag)|BaseMode(code))
}

func (k *Keyboard) SetKeyModeAll(code byte) error {
	modes, err := k.getMagU8(subKeyMode)
	if err != nil {
		return err
	}
	image := make([]byte, matrixKeys)
	for i, m := range modes {
		image[i] = (m & rtFlag) | BaseMode(code)
	}
	if err := k.setMagAll(subKeyMode, image); err != nil {
		return err
	}
	return k.readbackRetry(func() (bool, error) {
		now, err := k.getMagU8(subKeyMode)
		if err != nil {
			return false, err
		}
		return bytes.Equal(now, image), nil
	})
}

func (k *Keyboard) SetRapidTrigger(key int, on bool) error {
	if err := checkKey(key); err != nil {
		return err
	}
	modes, err := k.getMagU8(subKeyMode)
	if err != nil {
		return err
	}
	full := modes[key] &^ rtFlag
	if on {
		full |= rtFlag
	}
	return k.writeKeyMode(key, full)
}

func (k *Keyboard) SetRapidTriggerAll(on bool) error {
	modes, err := k.getMagU8(subKeyMode)
	if err != nil {
		return err
	}
	for i := range modes {
		if on {
			modes[i] |= rtFlag
		} else {
			modes[i] &^= rtFlag
		}
	}
	if err := k.setMagAll(subKeyMode, modes); err != nil {
		return err
	}
	return k.readbackRetry(func() (bool, error) {
		now, err := k.getMagU8(subKeyMode)
		if err != nil {
			return false, err
		}
		return bytes.Equal(now, modes), nil
	})
}

// SetModTapTime sets one key's Mod-Tap tap-vs-hold decision time, rounded
// down to the ModTapStepMs wire step.
func (k *Keyboard) SetModTapTime(key int, ms int) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if ms < 0 || ms > 255*ModTapStepMs {
		return fmt.Errorf("mod-tap time %dms out of range 0..%dms", ms, 255*ModTapStepMs)
	}
	steps := byte(ms / ModTapStepMs)
	if err := k.setMagKey(subModTapTime, key, true, []byte{steps}); err != nil {
		return err
	}
	return k.readbackRetry(func() (bool, error) {
		times, err := k.getMagU8(subModTapTime)
		if err != nil {
			return false, err
		}
		return times[key] == steps, nil
	})
}

func (k *Keyboard) GetSnapBinds() ([]byte, error) {
	return k.getMagU8(subSnapTap)
}

// SetSnapPair binds two keys as a snap-tap (SOCD) pair.
func (k *Keyboard) SetSnapPair(a, b int) error {
	if err := checkKey(a); err != nil {
		return err
	}
	if err := checkKey(b); err != nil {
		return err
	}
	if a == b {
		return errors.New("a snap-tap pair needs two different keys")
	}
	modes, err := k.getMagU8(subKeyMode)
	if err != nil {
		return err
	}
	for _, key := range [2]int{a, b} {
		if err := k.writeKeyMode(key, (modes[key]&rtFlag)|modeSnapTap); err != nil {
			return err
		}
	}
	// Only the last write commits; see setMagKey.
	if err := k.setMagKey(subSnapTap, a, false, []byte{byte(b)}); err != nil {
		return err
	}
	return k.setMagKey(subSnapTap, b, true, []byte{byte(a)})
}

func (k *Keyboard) ClearSnap(key int) error {
	if err := checkKey(key); err != nil {
		return err
	}
	binds, err := k.getMagU8(subSnapTap)
	if err != nil {
		return err
	}
	modes, err := k.getMagU8(subKeyMode)
	if err != nil {
		return err
	}
	if BaseMode(modes[key]) == modeSnapTap {
		if err := k.writeKeyMode(key, (modes[key]&rtFlag)|modeNormal); err != nil {
			return err
		}
	}
	partner := binds[key]
	valid := partner != SnapTapUnbound && int(partner) < matrixKeys
	if valid && BaseMode(modes[partner]) == modeSnapTap {
		if err := k.writeKeyMode(int(partner), (modes[partner]&rtFlag)|modeNormal); err != nil {
			return err
		}
	}
	// !valid: without a partner this is the only write, so it must commit.
	if err := k.setMagKey(subSnapTap, key, !valid, []byte{SnapTapUnbound}); err != nil {
		return err
	}
	if !valid {
		return nil
	}
	return k.setMagKey(subSnapTap, int(partner), true, []byte{SnapTapUnbound})
}

// SetDKSTravel sets the DKS trigger-point travel. The key must be in DKS
// mode (SetKeyMode) for it to take effect.
func (k *Keyboard) SetDKSTravel(key int, raw uint16) error {
	return k.setTravelKey(subDKSTravel, key, raw)
}

// SetDKSModes writes the four packed DKS binding-row bytes. The key must be
// in DKS mode (SetKeyMode) for them to take effect.
func (k *Keyboard) SetDKSModes(key int, modes [4]byte) error {
	if err := k.setMagKey(subDKSModesSet, key, true, modes[:]); err != nil {
		return err
	}
	return k.readbackRetry(func() (bool, error) {
		blob, err := k.getMagBlob(subDKSModesGet, 8)
		if err != nil {
			return false, err
		}
		return DKSModesFor(blob, key) == modes, nil
	})
}

func DKSModesFor(blob []byte, key int) [4]byte {
	var out [4]byte
	for i := range out {
		if off := i*matrixKeys + key; off < len(blob) {
			out[i] = blob[off]
		}
	}
	return out
}

// Triggers holds every key's trigger configuration, indexed by matrix
// position. Optional tables read as zero on unsupported firmware.
type Triggers struct {
	Modes                       []byte
	Press, Lift                 []uint16
	RTPress, RTLift             []uint16
	BottomDeadzone, TopDeadzone []uint16
	DKSTravel                   []uint16
	DKSModes                    []byte
	ModTapMs                    []int
	SnapPartner                 []byte
}

func (k *Keyboard) GetTriggers() (*Triggers, error) {
	t := &Triggers{}
	var err error
	if t.Modes, err = k.getMagU8(subKeyMode); err != nil {
		return nil, err
	}
	if t.Press, err = k.getMagU16(subPressTravel); err != nil {
		return nil, err
	}
	if t.Lift, err = k.getMagU16(subLiftTravel); err != nil {
		return nil, err
	}
	// Optional sub-commands: older firmware echoes the request frame instead
	// of answering, so failures read as zero-filled tables.
	optU16 := func(sub byte) []uint16 {
		v, err := k.getMagU16(sub)
		if err != nil {
			return make([]uint16, matrixKeys)
		}
		return v
	}
	optU8 := func(sub byte) []byte {
		v, err := k.getMagU8(sub)
		if err != nil {
			return make([]byte, matrixKeys)
		}
		return v
	}
	t.RTPress = optU16(subRTPress)
	t.RTLift = optU16(subRTLift)
	t.BottomDeadzone = optU16(subBottomDeadzone)
	t.TopDeadzone = optU16(subTopDeadzone)
	t.DKSTravel = optU16(subDKSTravel)
	if blob, err := k.getMagBlob(subDKSModesGet, 8); err == nil {
		t.DKSModes = blob
	} else {
		t.DKSModes = make([]byte, 8*reportSize)
	}
	steps := optU8(subModTapTime)
	t.ModTapMs = make([]int, len(steps))
	for i, s := range steps {
		t.ModTapMs[i] = int(s) * ModTapStepMs
	}
	t.SnapPartner = optU8(subSnapTap)
	return t, nil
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
