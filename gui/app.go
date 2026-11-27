package main

import (
	"context"
	"fmt"
	"strings"

	"monsgeek-rgb/internal/rk"
)

type App struct {
	ctx context.Context
	kb  *rk.Keyboard
	err error
}

func NewApp() *App {
	kb, err := rk.Open()
	return &App{kb: kb, err: err}
}

func (a *App) startup(ctx context.Context) { a.ctx = ctx }

func (a *App) shutdown(ctx context.Context) {
	if a.kb != nil {
		a.kb.Close()
	}
}

func (a *App) kbErr() error {
	if a.err != nil {
		return a.err
	}
	return nil
}

type LEDState struct {
	Mode       string `json:"mode"`
	Brightness int    `json:"brightness"`
	Speed      int    `json:"speed"`
	Color      string `json:"color"`
	Dazzle     bool   `json:"dazzle"`
}

func (a *App) Modes() []string {
	return rk.LedModes
}

func (a *App) Device() (string, error) {
	if a.kb == nil {
		return "", a.kbErr()
	}
	id, ver, err := a.kb.Probe()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("device %d (0x%04X), firmware %d", id, id, ver), nil
}

func (a *App) GetLED() (LEDState, error) {
	if a.kb == nil {
		return LEDState{}, a.kbErr()
	}
	p, err := a.kb.GetLED()
	if err != nil {
		return LEDState{}, err
	}
	return LEDState{
		Mode:       rk.LedModes[p.Mode],
		Brightness: int(p.Brightness),
		Speed:      int(p.Speed),
		Color:      fmt.Sprintf("#%02X%02X%02X", p.R, p.G, p.B),
		Dazzle:     p.Dazzle,
	}, nil
}

func (a *App) SetLED(mode string, brightness, speed int, color string, dazzle bool) (LEDState, error) {
	if a.kb == nil {
		return LEDState{}, a.kbErr()
	}
	p := &rk.LEDParams{
		Brightness: byte(min(max(brightness, 0), rk.BrightnessMax)),
		Speed:      byte(min(max(speed, 0), rk.SpeedMax)),
		Dazzle:     dazzle,
	}
	var err error
	p.Mode, err = rk.ParseMode(mode)
	if err != nil {
		return LEDState{}, err
	}
	p.R, p.G, p.B, err = rk.ParseColor(strings.TrimPrefix(color, "#"))
	if err != nil {
		return LEDState{}, err
	}
	if err := a.kb.SetLED(p); err != nil {
		return LEDState{}, err
	}
	return a.GetLED()
}
