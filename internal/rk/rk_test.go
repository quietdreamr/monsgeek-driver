package rk

import "testing"

func TestBuildFrameChecksum(t *testing.T) {
	// GET_USB_VERSION, no data, Bit7: checksum at byte 7 = 255 - 0x8F
	f := buildFrame(cmdGetUsbVer, nil, false)
	if f[7] != 0x70 || f[8] != 0 {
		t.Fatalf("Bit7 checksum: got %02X %02X, want 70 00", f[7], f[8])
	}

	// SET_LEDPARAM: constant mode, speed 2, brightness 4, dazzle off, color 0000FF, Bit8.
	// Bytes 0..7 = 07 01 02 04 08 00 00 FF (sum 0x115), checksum = 255 - 0x15 = 0xEA at byte 8.
	data := []byte{0x01, 0x02, 0x04, dazzleOff, 0x00, 0x00, 0xFF}
	f = buildFrame(cmdSetLed, data, true)
	want := []byte{0x07, 0x01, 0x02, 0x04, 0x08, 0x00, 0x00, 0xFF, 0xEA}
	for i, w := range want {
		if f[i] != w {
			t.Fatalf("byte %d: got %02X, want %02X", i, f[i], w)
		}
	}
	if len(f) != reportSize {
		t.Fatalf("frame length: got %d, want %d", len(f), reportSize)
	}
}

func TestIsVendorConfig(t *testing.T) {
	// Observed on the keyboard's config interface: Usage Page 0xFFFF, Usage 0x02.
	if !isVendorConfig([]byte{0x06, 0xFF, 0xFF, 0x09, 0x02}) {
		t.Fatal("0xFFFF vendor descriptor not matched")
	}
	if !isVendorConfig([]byte{0x06, 0x00, 0xFF, 0x09, 0x02}) {
		t.Fatal("0xFF00 vendor descriptor not matched")
	}
	for _, d := range [][]byte{
		{0x05, 0x01, 0x09, 0x06},       // plain keyboard
		{0x06, 0xFF, 0xFF, 0x09, 0x01}, // wrong usage
		{0x06, 0x11, 0x00, 0x09, 0x02}, // wrong usage page
	} {
		if isVendorConfig(d) {
			t.Fatalf("non-vendor descriptor % X matched", d)
		}
	}
}

func TestParseModeColor(t *testing.T) {
	if m, _ := ParseMode("breathing"); m != 2 {
		t.Fatalf(`ParseMode("breathing") = %d, want 2`, m)
	}
	if m, _ := ParseMode("3"); m != 3 {
		t.Fatalf(`ParseMode("3") = %d, want 3`, m)
	}
	if _, err := ParseMode("disco"); err == nil {
		t.Fatal(`ParseMode("disco") should fail`)
	}
	r, g, b, err := ParseColor("#ff0044")
	if err != nil || r != 0xFF || g != 0x00 || b != 0x44 {
		t.Fatalf("ParseColor: got %02X %02X %02X err %v", r, g, b, err)
	}
	if _, _, _, err := ParseColor("red"); err == nil {
		t.Fatal(`ParseColor("red") should fail`)
	}
}
