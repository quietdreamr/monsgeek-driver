// Command monsgeek-rgb controls the RGB lighting on MonsGeek/Akko
// RongYuan (RY5088/YC3121) keyboards over a HID feature report.

package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"

	"monsgeek-rgb/internal/rk"
)

func main() {
	if len(os.Args) < 2 {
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
                         (key = matrix index; lists all keys when omitted)
  actuation set <mm> [key]
                         set actuation for one key, or all keys`)
		os.Exit(2)
	}
	kb, err := rk.Open()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer kb.Close()

	switch os.Args[1] {
	case "probe":
		id, ver, err := kb.Probe()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("device id: %d (0x%04X), firmware version %d\n", id, id, ver)
	case "modes":
		for i, m := range rk.LedModes {
			fmt.Printf("%2d  %s\n", i, m)
		}
	case "get":
		p, err := kb.GetLED()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("mode: %s\nbrightness: %d\nspeed: %d\ncolor: %02X%02X%02X\ndazzle: %v\n",
			rk.LedModes[p.Mode], p.Brightness, p.Speed, p.R, p.G, p.B, p.Dazzle)
	case "set":
		p, err := kb.GetLED()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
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
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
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
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		p.Dazzle = *dazzle
		if err := kb.SetLED(p); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("ok: %s, brightness %d, speed %d, %02X%02X%02X, dazzle %v\n",
			rk.LedModes[p.Mode], p.Brightness, p.Speed, p.R, p.G, p.B, p.Dazzle)
	case "actuation":
		if len(os.Args) < 3 || (os.Args[2] != "get" && os.Args[2] != "set") {
			fmt.Fprintln(os.Stderr, "usage: monsgeek-rgb actuation <get|set> ...\n  get [key]      show actuation point(s) in mm\n  set <mm> [key] set one key (matrix index), or all keys")
			os.Exit(2)
		}
		factor, err := kb.PrecisionFactor()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		decimals := map[int]int{10: 1, 100: 2, 200: 3, 1000: 3}[factor]
		mmFmt := fmt.Sprintf("%%.%dfmm", decimals)
		mmStr := func(raw uint16) string {
			return fmt.Sprintf(mmFmt, float64(raw)/float64(factor))
		}
		switch os.Args[2] {
		case "get":
			vals, err := kb.GetActuation()
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			if len(os.Args) >= 4 {
				key, err := strconv.Atoi(os.Args[3])
				if err != nil || key < 0 || key >= len(vals) {
					fmt.Fprintf(os.Stderr, "bad key %q, want 0..%d\n", os.Args[3], len(vals)-1)
					os.Exit(2)
				}
				fmt.Printf("key %d: %s (raw %d)\n", key, mmStr(vals[key]), vals[key])
				break
			}
			n := 0
			for i, v := range vals {
				if v != 0 {
					fmt.Printf("%3d  %s\n", i, mmStr(v))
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
			mm, err := strconv.ParseFloat(os.Args[3], 64)
			if err != nil || mm <= 0 || mm > 4 {
				fmt.Fprintf(os.Stderr, "bad actuation %q, want 0..4mm\n", os.Args[3])
				os.Exit(2)
			}
			raw := uint16(mm*float64(factor) + 0.5)
			if raw == 0 {
				fmt.Fprintf(os.Stderr, "actuation %q is below the minimum step (%s)\n", os.Args[3], mmStr(1))
				os.Exit(2)
			}
			if len(os.Args) >= 5 {
				key, err := strconv.Atoi(os.Args[4])
				if err != nil {
					fmt.Fprintf(os.Stderr, "bad key %q\n", os.Args[4])
					os.Exit(2)
				}
				if err := kb.SetActuation(key, raw); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				fmt.Printf("ok: key %d actuation %s\n", key, mmStr(raw))
				break
			}
			n, err := kb.SetActuationAll(raw)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Printf("ok: %d keys set to %s\n", n, mmStr(raw))
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
}
