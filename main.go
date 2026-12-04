// Command monsgeek-rgb controls the RGB lighting on MonsGeek/Akko
// RongYuan (RY5088/YC3121) keyboards over a HID feature report.

package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"monsgeek-rgb/internal/rk"

	tea "github.com/charmbracelet/bubbletea"
)

func fatal(v any) {
	fmt.Fprintln(os.Stderr, v)
	os.Exit(1)
}

func usage() {
	fmt.Println(`usage: monsgeek-rgb <command>
  probe                  identify keyboard (device id, firmware version)
  get                    show current RGB settings
  modes                  list LED modes
  set [flags]            change RGB (flags override current values):
     -mode NAME|NR         LED mode (see "modes")
     -brightness 0-4
     -speed 0-4            0 = slow, 4 = fast
     -color RRGGBB
     -dazzle               rainbow color cycle (ignores color)
  actuation get [key]     show hall-effect actuation point(s) in mm
  actuation set <mm> [key]
                         set actuation for one key, or all keys
  triggers [key]          show trigger settings (mode, RT, release, ...)
  mode <NAME> [key]       base trigger mode: normal, dks, modtap, togglehold,
                         toggledots, snaptap
  rt <on|off> [key]       rapid trigger flag
  rt-press <mm> [key]     rapid trigger press sensitivity
  rt-lift <mm> [key]      rapid trigger lift sensitivity
  release <mm> [key]      release point
  deadzone <bottom|top> <mm>
                         dead zone travel, all keys (0 = disabled)
  modtap <key> <ms>       mod-tap tap/hold decision time
  snap                    list snap-tap (SOCD) pairs
  snap <a> <b>            bind two keys as a snap-tap pair
  snap clear <key>        remove a key's snap-tap binding
  dks <key> travel <mm>   DKS trigger-point travel (needs "mode dks <key>")
  dks <key> modes <b0> <b1> <b2> <b3>
  dks <key> modes <b0> <b1> <b2> <b3>
                         DKS packed binding-row bytes
  rgb <slot> get [key]   show a slot's per-key colors (slot 0-4)
  rgb <slot> set <RRGGBB> [key ...]
                         fill the whole slot (or listed keys) with one color
  rgb <slot> set <key>=<RRGGBB> ...
                         set individual key colors
  rgb <slot> apply       display a slot (LED mode "userpicture")
  tui                   interactive RGB settings UI`)
	os.Exit(2)
}

type mmUnit struct {
	factor int
	format string
}

func mmUnitFor(kb *rk.Keyboard) (mmUnit, error) {
	factor, err := kb.PrecisionFactor()
	if err != nil {
		return mmUnit{}, err
	}
	decimals := map[int]int{10: 1, 100: 2, 200: 3, 1000: 3}[factor]
	return mmUnit{factor: factor, format: fmt.Sprintf("%%.%dfmm", decimals)}, nil
}

func (u mmUnit) mm(raw uint16) string {
	return fmt.Sprintf(u.format, float64(raw)/float64(u.factor))
}

func (u mmUnit) parse(s string, allowZero bool) (uint16, error) {
	mm, err := strconv.ParseFloat(s, 64)
	if err != nil || mm < 0 || mm > 4 {
		return 0, fmt.Errorf("bad value %q, want 0..4mm", s)
	}
	if mm == 0 && !allowZero {
		return 0, fmt.Errorf("bad value %q, want > 0mm", s)
	}
	raw := uint16(mm*float64(u.factor) + 0.5)
	if raw == 0 && !allowZero {
		return 0, fmt.Errorf("value %q is below the minimum step (%s)", s, u.mm(1))
	}
	return raw, nil
}

func parseKey(s string) (int, error) {
	key, err := strconv.Atoi(s)
	if err != nil || key < 0 || key >= rk.MatrixKeys {
		return 0, fmt.Errorf("bad key %q, want 0..%d", s, rk.MatrixKeys-1)
	}
	return key, nil
}

func parseUserPicKey(s string) (int, error) {
	key, err := strconv.Atoi(s)
	if err != nil || key < 0 || key >= rk.UserPicKeys {
		return 0, fmt.Errorf("bad key %q, want 0..%d", s, rk.UserPicKeys-1)
	}
	return key, nil
}

func parseByte(s string) (byte, error) {
	v, err := strconv.ParseUint(s, 0, 8)
	if err != nil {
		return 0, fmt.Errorf("bad byte %q", s)
	}
	return byte(v), nil
}

func travelArgs(u mmUnit, args []string) (raw uint16, key int, all bool, err error) {
	if len(args) < 1 {
		return 0, 0, false, fmt.Errorf("missing <mm> argument")
	}
	raw, err = u.parse(args[0], false)
	if err != nil {
		return 0, 0, false, err
	}
	if len(args) > 1 {
		key, err = parseKey(args[1])
		if err != nil {
			return 0, 0, false, err
		}
		return raw, key, false, nil
	}
	return raw, 0, true, nil
}

func printTrigger(t *rk.Triggers, key int, u mmUnit) {
	rt := "off"
	if t.Modes[key]&rk.RTFlag != 0 {
		rt = "on"
	}
	fmt.Printf("mode:             %s (rapid trigger %s)\n", rk.KeyModeName(t.Modes[key]), rt)
	fmt.Printf("actuation:        %s (raw %d)\n", u.mm(t.Press[key]), t.Press[key])
	fmt.Printf("release:          %s\n", u.mm(t.Lift[key]))
	fmt.Printf("rt press:         %s\n", u.mm(t.RTPress[key]))
	fmt.Printf("rt lift:          %s\n", u.mm(t.RTLift[key]))
	fmt.Printf("bottom deadzone:  %s\n", u.mm(t.BottomDeadzone[key]))
	fmt.Printf("top deadzone:     %s\n", u.mm(t.TopDeadzone[key]))
	if t.ModTapMs[key] > 0 {
		fmt.Printf("mod-tap time:     %dms\n", t.ModTapMs[key])
	}
	if p := t.SnapPartner[key]; p != rk.SnapTapUnbound && int(p) < rk.MatrixKeys {
		fmt.Printf("snap-tap partner: key %d\n", p)
	}
	if rk.BaseMode(t.Modes[key]) == rk.ModeDKS && t.DKSTravel[key] > 0 {
		m := rk.DKSModesFor(t.DKSModes, key)
		fmt.Printf("dks travel:       %s\ndks modes:        %02X %02X %02X %02X\n",
			u.mm(t.DKSTravel[key]), m[0], m[1], m[2], m[3])
	}
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	kb, err := rk.Open()
	if err != nil {
		fatal(err)
	}
	defer func() { _ = kb.Close() }()

	switch os.Args[1] {
	case "probe":
		id, ver, err := kb.Probe()
		if err != nil {
			fatal(err)
		}
		fmt.Printf("device id: %d (0x%04X), firmware version %d\n", id, id, ver)
	case "modes":
		for i, m := range rk.LedModes {
			fmt.Printf("%2d  %s\n", i, m)
		}
	case "get":
		p, err := kb.GetLED()
		if err != nil {
			fatal(err)
		}
		fmt.Printf("mode: %s\nbrightness: %d\nspeed: %d\ncolor: %02X%02X%02X\ndazzle: %v\n",
			rk.LedModes[p.Mode], p.Brightness, p.Speed, p.R, p.G, p.B, p.Dazzle)
	case "set":
		p, err := kb.GetLED()
		if err != nil {
			fatal(err)
		}
		fs := flag.NewFlagSet("set", flag.ExitOnError)
		mode := fs.String("mode", "", "")
		brightness := fs.Int("brightness", -1, "")
		speed := fs.Int("speed", -1, "")
		color := fs.String("color", "", "")
		dazzle := fs.Bool("dazzle", p.Dazzle, "")
		fs.Parse(os.Args[2:])
		if *mode != "" {
			p.Mode, err = rk.ParseMode(*mode)
			if err != nil {
				fatal(err)
			}
		}
		if *brightness >= 0 {
			p.Brightness = byte(min(*brightness, rk.BrightnessMax))
		}
		if *speed >= 0 {
			p.Speed = byte(min(*speed, rk.SpeedMax))
		}
		if *color != "" {
			p.R, p.G, p.B, err = rk.ParseColor(*color)
			if err != nil {
				fatal(err)
			}
		}
		p.Dazzle = *dazzle
		if err := kb.SetLED(p); err != nil {
			fatal(err)
		}
		fmt.Printf("ok: %s, brightness %d, speed %d, %02X%02X%02X, dazzle %v\n",
			rk.LedModes[p.Mode], p.Brightness, p.Speed, p.R, p.G, p.B, p.Dazzle)
	case "actuation":
		if len(os.Args) < 3 || (os.Args[2] != "get" && os.Args[2] != "set") {
			fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb actuation <get|set> ...\n  get [key]      show actuation point(s) in mm\n  set <mm> [key] set one key (matrix index), or all keys")
			os.Exit(2)
		}
		u, err := mmUnitFor(kb)
		if err != nil {
			fatal(err)
		}
		switch os.Args[2] {
		case "get":
			vals, err := kb.GetActuation()
			if err != nil {
				fatal(err)
			}
			if len(os.Args) >= 4 {
				key, err := parseKey(os.Args[3])
				if err != nil {
					fatal(err)
				}
				fmt.Printf("key %d: %s (raw %d)\n", key, u.mm(vals[key]), vals[key])
				break
			}
			n := 0
			for i, v := range vals {
				if v != 0 {
					fmt.Printf("%3d  %s\n", i, u.mm(v))
					n++
				}
			}
			if n == 0 {
				fmt.Println("no keys found (magnetism table empty)")
			}
		case "set":
			if len(os.Args) < 4 {
				fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb actuation set <mm> [key]")
				os.Exit(2)
			}
			raw, err := u.parse(os.Args[3], false)
			if err != nil {
				fatal(err)
			}
			if len(os.Args) >= 5 {
				key, err := parseKey(os.Args[4])
				if err != nil {
					fatal(err)
				}
				if err := kb.SetActuation(key, raw); err != nil {
					fatal(err)
				}
				fmt.Printf("ok: key %d actuation %s\n", key, u.mm(raw))
				break
			}
			n, err := kb.SetActuationAll(raw)
			if err != nil {
				fatal(err)
			}
			fmt.Printf("ok: %d keys set to %s\n", n, u.mm(raw))
		}
	case "triggers":
		t, err := kb.GetTriggers()
		if err != nil {
			fatal(err)
		}
		u, err := mmUnitFor(kb)
		if err != nil {
			fatal(err)
		}
		if len(os.Args) >= 3 {
			key, err := parseKey(os.Args[2])
			if err != nil {
				fatal(err)
			}
			printTrigger(t, key, u)
			break
		}
		fmt.Printf("%3s  %-11s %3s  %-7s %-7s %-7s %-7s %-7s %-7s %-6s %-5s\n",
			"key", "mode", "rt", "press", "release", "rtpress", "rtlift", "b-dz", "t-dz", "mt", "snap")
		for i, press := range t.Press {
			if press == 0 {
				continue
			}
			rt := "off"
			if t.Modes[i]&rk.RTFlag != 0 {
				rt = "on"
			}
			mt := "-"
			if t.ModTapMs[i] > 0 {
				mt = strconv.Itoa(t.ModTapMs[i])
			}
			snap := "-"
			if p := t.SnapPartner[i]; p != rk.SnapTapUnbound && int(p) < rk.MatrixKeys {
				snap = strconv.Itoa(int(p))
			}
			line := fmt.Sprintf("%3d  %-11s %3s  %-7s %-7s %-7s %-7s %-7s %-7s %-6s %-5s",
				i, rk.KeyModeName(t.Modes[i]), rt,
				u.mm(press), u.mm(t.Lift[i]), u.mm(t.RTPress[i]), u.mm(t.RTLift[i]),
				u.mm(t.BottomDeadzone[i]), u.mm(t.TopDeadzone[i]), mt, snap)
			if rk.BaseMode(t.Modes[i]) == rk.ModeDKS && t.DKSTravel[i] > 0 {
				m := rk.DKSModesFor(t.DKSModes, i)
				line += fmt.Sprintf("  dks %s [%02X %02X %02X %02X]",
					u.mm(t.DKSTravel[i]), m[0], m[1], m[2], m[3])
			}
			fmt.Println(line)
		}
	case "mode":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb mode <normal|dks|modtap|togglehold|toggledots|snaptap> [key]")
			os.Exit(2)
		}
		code, err := rk.ParseKeyMode(os.Args[2])
		if err != nil {
			fatal(err)
		}
		if len(os.Args) >= 4 {
			key, err := parseKey(os.Args[3])
			if err != nil {
				fatal(err)
			}
			if err := kb.SetKeyMode(key, code); err != nil {
				fatal(err)
			}
			fmt.Printf("ok: key %d mode %s\n", key, os.Args[2])
			break
		}
		if err := kb.SetKeyModeAll(code); err != nil {
			fatal(err)
		}
		fmt.Printf("ok: all keys mode %s\n", os.Args[2])
	case "rt":
		if len(os.Args) < 3 || (os.Args[2] != "on" && os.Args[2] != "off") {
			fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb rt <on|off> [key]")
			os.Exit(2)
		}
		on := os.Args[2] == "on"
		if len(os.Args) >= 4 {
			key, err := parseKey(os.Args[3])
			if err != nil {
				fatal(err)
			}
			if err := kb.SetRapidTrigger(key, on); err != nil {
				fatal(err)
			}
			fmt.Printf("ok: key %d rapid trigger %s\n", key, os.Args[2])
			break
		}
		if err := kb.SetRapidTriggerAll(on); err != nil {
			fatal(err)
		}
		fmt.Printf("ok: rapid trigger %s on all keys\n", os.Args[2])
	case "rt-press", "rt-lift", "release":
		u, err := mmUnitFor(kb)
		if err != nil {
			fatal(err)
		}
		raw, key, all, err := travelArgs(u, os.Args[2:])
		if err != nil {
			fatal(err)
		}
		setKey := map[string]func(int, uint16) error{
			"rt-press": kb.SetRTPress,
			"rt-lift":  kb.SetRTLift,
			"release":  kb.SetRelease,
		}[os.Args[1]]
		setAll := map[string]func(uint16) (int, error){
			"rt-press": kb.SetRTPressAll,
			"rt-lift":  kb.SetRTLiftAll,
			"release":  kb.SetReleaseAll,
		}[os.Args[1]]
		if all {
			n, err := setAll(raw)
			if err != nil {
				fatal(err)
			}
			fmt.Printf("ok: %d keys %s %s\n", n, os.Args[1], u.mm(raw))
			break
		}
		if err := setKey(key, raw); err != nil {
			fatal(err)
		}
		fmt.Printf("ok: key %d %s %s\n", key, os.Args[1], u.mm(raw))
	case "deadzone":
		if len(os.Args) < 4 || (os.Args[2] != "bottom" && os.Args[2] != "top") {
			fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb deadzone <bottom|top> <mm>")
			os.Exit(2)
		}
		u, err := mmUnitFor(kb)
		if err != nil {
			fatal(err)
		}
		raw, err := u.parse(os.Args[3], true)
		if err != nil {
			fatal(err)
		}
		set := kb.SetBottomDeadzoneAll
		side := "bottom"
		if os.Args[2] == "top" {
			set = kb.SetTopDeadzoneAll
			side = "top"
		}
		n, err := set(raw)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("ok: %d keys %s deadzone %s\n", n, side, u.mm(raw))
	case "modtap":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb modtap <key> <ms>")
			os.Exit(2)
		}
		key, err := parseKey(os.Args[2])
		if err != nil {
			fatal(err)
		}
		ms, err := strconv.Atoi(os.Args[3])
		if err != nil {
			fatal(fmt.Errorf("bad time %q", os.Args[3]))
		}
		if err := kb.SetModTapTime(key, ms); err != nil {
			fatal(err)
		}
		fmt.Printf("ok: key %d mod-tap time %dms\n", key, ms/rk.ModTapStepMs*rk.ModTapStepMs)
	case "snap":
		switch {
		case len(os.Args) == 4 && os.Args[2] == "clear":
			key, err := parseKey(os.Args[3])
			if err != nil {
				fatal(err)
			}
			if err := kb.ClearSnap(key); err != nil {
				fatal(err)
			}
			fmt.Printf("ok: cleared snap-tap binding for key %d\n", key)
		case len(os.Args) == 4:
			a, err := parseKey(os.Args[2])
			if err != nil {
				fatal(err)
			}
			b, err := parseKey(os.Args[3])
			if err != nil {
				fatal(err)
			}
			if err := kb.SetSnapPair(a, b); err != nil {
				fatal(err)
			}
			fmt.Printf("ok: keys %d <-> %d bound as snap-tap pair\n", a, b)
		case len(os.Args) == 2:
			binds, err := kb.GetSnapBinds()
			if err != nil {
				fatal(err)
			}
			n := 0
			for i, p := range binds {
				if p != rk.SnapTapUnbound && int(p) < rk.MatrixKeys {
					fmt.Printf("key %2d <-> %d\n", i, p)
					n++
				}
			}
			if n == 0 {
				fmt.Println("no snap-tap bindings")
			}
		default:
			fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb snap [<a> <b> | clear <key>]")
			os.Exit(2)
		}
	case "dks":
		if len(os.Args) < 4 || (os.Args[3] != "travel" && os.Args[3] != "modes") {
			fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb dks <key> travel <mm>\n       monsgeek-rgb dks <key> modes <b0> <b1> <b2> <b3>")
			os.Exit(2)
		}
		key, err := parseKey(os.Args[2])
		if err != nil {
			fatal(err)
		}
		switch os.Args[3] {
		case "travel":
			if len(os.Args) < 5 {
				fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb dks <key> travel <mm>")
				os.Exit(2)
			}
			u, err := mmUnitFor(kb)
			if err != nil {
				fatal(err)
			}
			raw, err := u.parse(os.Args[4], false)
			if err != nil {
				fatal(err)
			}
			if err := kb.SetDKSTravel(key, raw); err != nil {
				fatal(err)
			}
			fmt.Printf("ok: key %d dks travel %s\n", key, u.mm(raw))
		case "modes":
			if len(os.Args) < 8 {
				fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb dks <key> modes <b0> <b1> <b2> <b3>")
				os.Exit(2)
			}
			var modes [4]byte
			for i := range modes {
				b, err := parseByte(os.Args[4+i])
				if err != nil {
					fatal(err)
				}
				modes[i] = b
			}
			if err := kb.SetDKSModes(key, modes); err != nil {
				fatal(err)
			}
			fmt.Printf("ok: key %d dks modes %02X %02X %02X %02X\n",
				key, modes[0], modes[1], modes[2], modes[3])
		}
	case "rgb":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb rgb <slot 0-4> <get [key] | set <RRGGBB> [key ...] | set <key>=<RRGGBB> ... | apply>")
			os.Exit(2)
		}
		slot, err := strconv.Atoi(os.Args[2])
		if err != nil || slot < 0 || slot >= rk.UserPicSlots {
			fatal(fmt.Errorf("bad slot %q, want 0..%d", os.Args[2], rk.UserPicSlots-1))
		}
		switch os.Args[3] {
		case "get":
			data, err := kb.GetUserPic(slot)
			if err != nil {
				fatal(err)
			}
			if len(os.Args) >= 5 {
				key, err := parseUserPicKey(os.Args[4])
				if err != nil {
					fatal(err)
				}
				fmt.Printf("key %d: %02X%02X%02X\n", key, data[key*3], data[key*3+1], data[key*3+2])
				break
			}
			n := 0
			for i := range rk.UserPicKeys {
				r, g, b := data[i*3], data[i*3+1], data[i*3+2]
				if r|g|b != 0 {
					fmt.Printf("%3d  %02X%02X%02X\n", i, r, g, b)
					n++
				}
			}
			if n == 0 {
				fmt.Println("slot is empty (all keys black)")
			}
		case "set":
			if len(os.Args) < 5 {
				fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb rgb <slot> set <RRGGBB> [key ...]  |  <key>=<RRGGBB> ...")
				os.Exit(2)
			}
			data, err := kb.GetUserPic(slot)
			if err != nil {
				fatal(err)
			}
			setColor := func(key int, r, g, b byte) {
				data[key*3], data[key*3+1], data[key*3+2] = r, g, b
			}
			if strings.Contains(os.Args[4], "=") {
				for _, arg := range os.Args[4:] {
					kv := strings.SplitN(arg, "=", 2)
					if len(kv) != 2 {
						fatal(fmt.Errorf("bad argument %q, want <key>=<RRGGBB>", arg))
					}
					key, err := parseUserPicKey(kv[0])
					if err != nil {
						fatal(err)
					}
					r, g, b, err := rk.ParseColor(kv[1])
					if err != nil {
						fatal(err)
					}
					setColor(key, r, g, b)
				}
				if err := kb.SetUserPic(slot, data); err != nil {
					fatal(err)
				}
				fmt.Printf("ok: slot %d updated\n", slot)
				break
			}
			r, g, b, err := rk.ParseColor(os.Args[4])
			if err != nil {
				fatal(err)
			}
			keys := os.Args[5:]
			if len(keys) == 0 {
				for i := range rk.UserPicKeys {
					setColor(i, r, g, b)
				}
			}
			for _, ks := range keys {
				key, err := parseUserPicKey(ks)
				if err != nil {
					fatal(err)
				}
				setColor(key, r, g, b)
			}
			if err := kb.SetUserPic(slot, data); err != nil {
				fatal(err)
			}
			fmt.Printf("ok: slot %d, %d keys set to %02X%02X%02X\n", slot, max(len(keys), rk.UserPicKeys), r, g, b)
		case "apply":
			p, err := kb.GetLED()
			if err != nil {
				fatal(err)
			}
			p.Mode, err = rk.ParseMode("userpicture")
			if err != nil {
				fatal(err)
			}
			p.UserPicSlot = byte(slot)
			if err := kb.SetLED(p); err != nil {
				fatal(err)
			}
			fmt.Printf("ok: displaying slot %d (userpicture mode)\n", slot)
		default:
			fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb rgb <slot> <get|set|apply>")
			os.Exit(2)
		}
	case "tui":
		kb.NoVerify = true
		m, err := newTUI(kb)
		if err != nil {
			fatal(err)
		}
		if _, err := tea.NewProgram(m).Run(); err != nil {
			fatal(err)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
}
