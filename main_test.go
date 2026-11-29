package main

import "testing"

func TestMMUnit(t *testing.T) {
	u := mmUnit{factor: 100, format: "%.2fmm"}
	tests := []struct {
		in        string
		allowZero bool
		want      uint16
		wantErr   bool
	}{
		{"3.95", false, 395, false},
		{"4", false, 400, false},
		{"0.004", false, 0, true}, // rounds to raw 0, below the minimum step
		{"0", false, 0, true},
		{"0", true, 0, false},
		{"4.1", false, 0, true},
		{"-1", false, 0, true},
		{"abc", false, 0, true},
	}
	for _, tt := range tests {
		got, err := u.parse(tt.in, tt.allowZero)
		if (err != nil) != tt.wantErr {
			t.Errorf("parse(%q, allowZero=%v): err = %v", tt.in, tt.allowZero, err)
			continue
		}
		if got != tt.want {
			t.Errorf("parse(%q, allowZero=%v) = %d, want %d", tt.in, tt.allowZero, got, tt.want)
		}
	}
	if s := u.mm(395); s != "3.95mm" {
		t.Errorf("mm(395) = %q, want 3.95mm", s)
	}
}
