// LED parameter commands: GET_LEDPARAM 0x87 / SET_LEDPARAM 0x07.
// Speed is inverted on the wire (0 = fast), brightness is 0-4,
// the option byte is 7 (dazzle/rainbow cycle on) or 8 (off).

package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ledModes = []string{
	"off", "constant", "breathing", "neon", "wave", "ripple", "raindrop", "snake",
	"reactive", "converge", "sine", "kaleidoscope", "linewave", "userpicture", "laser",
	"circlewave", "rainbow", "raindown", "meteor", "reactiveoff", "musicpatterns",
	"screensync", "musicbars", "train", "fireworks", "perkey",
}

type ledParams struct {
	mode       byte
	speed      byte
	brightness byte
	dazzle     bool
	r, g, b    byte
}

func (k *keyboard) getLED() (*ledParams, error) {
	resp, err := k.query(cmdGetLed, nil, false)
	if err != nil {
		return nil, err
	}
	p := &ledParams{
		mode:       resp[2],
		speed:      speedMax - min(resp[3], speedMax),
		brightness: resp[4],
		dazzle:     resp[5]&0x0F == dazzleOn,
		r:          resp[6],
		g:          resp[7],
		b:          resp[8],
	}
	if p.mode >= byte(len(ledModes)) {
		return nil, fmt.Errorf("unknown LED mode %d", p.mode)
	}
	return p, nil
}

func (k *keyboard) setLED(p *ledParams) error {
	opt := byte(dazzleOff)
	if p.dazzle {
		opt = dazzleOn
	}
	data := []byte{p.mode, speedMax - min(p.speed, speedMax), min(p.brightness, brightnessMax), opt, p.r, p.g, p.b}
	if err := k.send(cmdSetLed, data, true); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	// The firmware's GET response can lag one read behind an applied change.
	for range 10 {
		cur, err := k.getLED()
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

func parseMode(s string) (byte, error) {
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err == nil && n >= 0 && n < len(ledModes) && strings.TrimSpace(s) == fmt.Sprint(n) {
		return byte(n), nil
	}
	for i, m := range ledModes {
		if m == strings.ToLower(strings.TrimSpace(s)) {
			return byte(i), nil
		}
	}
	return 0, fmt.Errorf("unknown mode %q", s)
}

func parseColor(s string) (r, g, b byte, err error) {
	s = strings.TrimPrefix(s, "#")
	h, err := hex.DecodeString(s)
	if err != nil || len(h) != 3 {
		return 0, 0, 0, fmt.Errorf("bad color %q, want RRGGBB", s)
	}
	return h[0], h[1], h[2], nil
}
