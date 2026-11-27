// Command monsgeek-rgb controls the RGB lighting on MonsGeek/Akko
// RongYuan (RY5088/YC3121) keyboards over a HID feature report.

package main

import (
	"flag"
	"fmt"
	"os"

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
     -dazzle               rainbow color cycle (ignores color)`)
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
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
}
