package main

import "testing"

func TestParseModeColor(t *testing.T) {
	if m, _ := parseMode("breathing"); m != 2 {
		t.Fatalf(`parseMode("breathing") = %d, want 2`, m)
	}
	if m, _ := parseMode("3"); m != 3 {
		t.Fatalf(`parseMode("3") = %d, want 3`, m)
	}
	if _, err := parseMode("disco"); err == nil {
		t.Fatal(`parseMode("disco") should fail`)
	}
	r, g, b, err := parseColor("#ff0044")
	if err != nil || r != 0xFF || g != 0x00 || b != 0x44 {
		t.Fatalf("parseColor: got %02X %02X %02X err %v", r, g, b, err)
	}
	if _, _, _, err := parseColor("red"); err == nil {
		t.Fatal(`parseColor("red") should fail`)
	}
}
