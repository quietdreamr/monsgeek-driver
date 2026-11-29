package rk

import "testing"

func TestBuildFrameChecksum(t *testing.T) {
	// GET_USB_VERSION, no data, Bit7: checksum at byte 7 = 255 - 0x8F
	f := buildFrame(cmdGetUsbVer, nil, false)
	if f[7] != 0x70 || f[8] != 0 {
		t.Fatalf("Bit7 checksum: got %02X %02X, want 70 00", f[7], f[8])
	}

	// Bit8: checksum at byte 8 = 255 - (sum of bytes 0..7) = 255 - 0x115&0xFF = 0xEA.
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

func TestMagnetismFrames(t *testing.T) {
	// Per-key "simple" SET: header [sub,0,key,commit,0,0] with the checksum
	// slot at data[6] between header and the u16 payload.
	f := buildFrame(cmdSetMag, []byte{subPressTravel, 0, 5, 1, 0, 0, 0, 0x14, 0x00}, false)
	sum := cmdSetMag + subPressTravel + 0 + 5 + 1
	if f[7] != byte(255-sum) {
		t.Fatalf("per-key checksum: got %02X, want %02X", f[7], 255-sum)
	}
	if f[8] != 0x14 || f[9] != 0x00 {
		t.Fatalf("payload must land after the checksum: got %02X %02X", f[8], f[9])
	}

	// Paged GET: [sub, flag=1, page].
	f = buildFrame(cmdGetMag, []byte{subPressTravel, 1, 2}, false)
	if f[1] != subPressTravel || f[2] != 1 || f[3] != 2 {
		t.Fatalf("GET header: got % 02X", f[1:4])
	}
	if f[7] != byte(255-(cmdGetMag+subPressTravel+1+2)) {
		t.Fatalf("GET checksum: got %02X", f[7])
	}

	// Paged SET: payload also starts after the checksum slot.
	f = buildFrame(cmdSetMag, []byte{subPressTravel, 1, 0, 0, 0, 0, 0, 0xAA, 0xBB}, false)
	if f[8] != 0xAA || f[9] != 0xBB {
		t.Fatalf("paged payload: got %02X %02X", f[8], f[9])
	}
}

func TestActuationOffsets(t *testing.T) {
	ry := &Keyboard{}
	yc := &Keyboard{pid: 0x4035}
	if ry.uiToFirmware(150) != 150 || ry.firmwareToUI(150) != 150 {
		t.Fatal("RY5088 boards must store travel values unchanged")
	}
	if yc.uiToFirmware(150) != 149 || yc.firmwareToUI(149) != 150 {
		t.Fatal("YiChip boards must shift travel values by one step")
	}
	if yc.uiToFirmware(1) != 0 {
		t.Fatal("YiChip minimum travel must map to firmware 0")
	}
	if yc.firmwareToUI(0) != 0 || ry.firmwareToUI(0) != 0 {
		t.Fatal("firmware 0 must stay 0: it marks a position without a switch")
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

func TestKeyModeHelpers(t *testing.T) {
	if c, err := ParseKeyMode(" SnapTap "); err != nil || c != modeSnapTap {
		t.Fatalf(`ParseKeyMode("SnapTap") = %d, %v`, c, err)
	}
	if _, err := ParseKeyMode("rapid"); err == nil {
		t.Fatal(`ParseKeyMode("rapid") should fail`)
	}
	if KeyModeName(modeDKS|rtFlag) != "dks" {
		t.Fatalf("KeyModeName must ignore the RT flag, got %q", KeyModeName(modeDKS|rtFlag))
	}
	if BaseMode(modeSnapTap|rtFlag) != modeSnapTap {
		t.Fatal("BaseMode must strip the rapid-trigger flag")
	}
}

func TestDKSModesFor(t *testing.T) {
	blob := make([]byte, 512)
	blob[7] = 0x09
	blob[128+7] = 0x15
	if got := DKSModesFor(blob, 7); got != [4]byte{0x09, 0x15, 0, 0} {
		t.Fatalf("DKSModesFor: got % 02X", got)
	}
	// Short blob (unsupported firmware reads zero): no panic, missing rows are 0.
	if got := DKSModesFor(blob[:64], 7); got != [4]byte{0x09, 0, 0, 0} {
		t.Fatalf("DKSModesFor on short blob: got % 02X", got)
	}
}

func TestUserPicFrames(t *testing.T) {
	// SET_USERPIC page: [cmd, slot, 0xFF, page, size, last, 0, checksum, rgb...].
	f := buildFrame(cmdSetUserPic, []byte{2, 0xFF, 3, 56, 1, 0, 0, 0xAA, 0xBB}, false)
	sum := cmdSetUserPic + 2 + 0xFF + 3 + 56 + 1
	if f[7] != byte(255-sum) {
		t.Fatalf("SET checksum: got %02X, want %02X", f[7], 255-sum)
	}
	if f[8] != 0xAA || f[9] != 0xBB {
		t.Fatalf("payload must land after the checksum slot: got % 02X", f[8:10])
	}

	f = buildFrame(cmdGetUserPic, []byte{2, 0xFF, 5}, false)
	if f[1] != 2 || f[2] != 0xFF || f[3] != 5 {
		t.Fatalf("GET header: got % 02X", f[1:4])
	}
	sum = cmdGetUserPic + 2 + 0xFF + 5
	if f[7] != byte(255-sum) {
		t.Fatalf("GET checksum: got %02X", f[7])
	}
}

func TestUserPicSlotCheck(t *testing.T) {
	ry := &Keyboard{}
	yc := &Keyboard{pid: 0x4035}
	if err := ry.checkUserPic(4); err != nil {
		t.Fatalf("slot 4 must be valid on RY5088: %v", err)
	}
	if err := ry.checkUserPic(5); err == nil {
		t.Fatal("slot 5 must be rejected")
	}
	if err := yc.checkUserPic(0); err == nil {
		t.Fatal("YiChip boards must reject userpic commands")
	}
}
