// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
)

// palette: los 13 colores nombrados al estilo VGA de los que derivan todos los estilos.
type palette struct {
	black, blue, green, cyan, red, lgray, dgray tcell.Color
	lblue, lgreen, lcyan, lred, yellow, white   tcell.Color
}

type theme struct {
	name  string
	label string
	pal   palette
}

func pc(n int) tcell.Color { return tcell.PaletteColor(n) }

// mono genera una paleta de fósforo a partir de un color base, fijando la luminancia de cada papel para que
// el texto se lea en todas las combinaciones (ver theme_test.go):
//   - fondo de ventanas casi negro; fondos de diálogos y menús claros (luminancia 0,45) con texto negro;
//   - barras de selección más oscuras que el fondo de los menús (0,22) y más claras que el de las ventanas (0,30);
//   - el rojo de las alertas es un rojo real (un ámbar/verde único no distingue un error de lo normal).
func mono(r, g, b float64) palette {
	l := func(t float64) tcell.Color { return monoLum(r, g, b, t) }
	return palette{
		black: rgb(0, 0, 0), blue: l(0.006), green: l(0.22), cyan: l(0.30), red: rgb(120, 0, 0),
		lgray: l(0.45), dgray: l(0.05), lblue: l(0.10), lgreen: l(1), lcyan: l(0.32),
		lred: rgb(255, 100, 80), yellow: l(0.38), white: l(1),
	}
}

// Temas integrados ("auto" se resuelve según los colores del terminal).
var themes = []theme{
	{"turbo", "Turbo Vision (24 bits)", palette{
		rgb(0, 0, 0), rgb(0, 0, 170), rgb(0, 170, 0), rgb(0, 170, 170), rgb(170, 0, 0),
		rgb(170, 170, 170), rgb(85, 85, 85), rgb(85, 85, 255), rgb(85, 255, 85),
		rgb(85, 255, 255), rgb(255, 105, 105), rgb(255, 255, 85), rgb(255, 255, 255)}},
	{"xterm256", "Paleta fija xterm-256", palette{
		pc(16), pc(19), pc(29), pc(37), pc(124), pc(248), pc(238),
		pc(63), pc(83), pc(87), pc(210), pc(227), pc(231)}},
	{"ansi", "ANSI 16 (colores del terminal)", palette{
		tcell.ColorBlack, tcell.ColorNavy, tcell.ColorGreen, tcell.ColorTeal, tcell.ColorMaroon,
		tcell.ColorSilver, tcell.ColorGray, tcell.ColorBlue, tcell.ColorLime,
		tcell.ColorAqua, tcell.ColorRed, tcell.ColorYellow, tcell.ColorWhite}},
	{"ambar", "Fósforo ámbar", mono(255, 176, 0)},
	{"verde", "Fósforo verde", mono(60, 255, 90)},
	{"oscuro", "Oscuro moderno", palette{
		rgb(0, 0, 0), rgb(26, 27, 38), rgb(64, 140, 84), rgb(122, 162, 247), rgb(170, 30, 50),
		rgb(192, 196, 208), rgb(86, 95, 137), rgb(70, 80, 110), rgb(158, 206, 106),
		rgb(125, 207, 255), rgb(247, 118, 142), rgb(224, 175, 104), rgb(220, 223, 228)}},
}

// defaultTheme se usa si no hay --theme, PLEX_THEME ni tema guardado.
const defaultTheme = "oscuro"

func (p *palette) slot(name string) *tcell.Color {
	switch name {
	case "black":
		return &p.black
	case "blue":
		return &p.blue
	case "green":
		return &p.green
	case "cyan":
		return &p.cyan
	case "red":
		return &p.red
	case "lgray":
		return &p.lgray
	case "dgray":
		return &p.dgray
	case "lblue":
		return &p.lblue
	case "lgreen":
		return &p.lgreen
	case "lcyan":
		return &p.lcyan
	case "lred":
		return &p.lred
	case "yellow":
		return &p.yellow
	case "white":
		return &p.white
	}
	return nil
}

func setPalette(p palette) {
	cBlack, cBlue, cGreen, cCyan, cRed, cLGray, cDGray = p.black, p.blue, p.green, p.cyan, p.red, p.lgray, p.dgray
	cLBlue, cLGreen, cLCyan, cLRed, cYellow, cWhite = p.lblue, p.lgreen, p.lcyan, p.lred, p.yellow, p.white
	resetStyleCache()
	rebuildStyles()
}

// parseColor acepta "#rrggbb" o un índice 0-255 de la paleta del terminal.
func parseColor(s string) (tcell.Color, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "#") && len(s) == 7 {
		v, err := strconv.ParseUint(s[1:], 16, 32)
		if err != nil {
			return 0, err
		}
		return rgb(int32(v>>16), int32(v>>8&0xff), int32(v&0xff)), nil
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 && n <= 255 {
		return pc(n), nil
	}
	return 0, fmt.Errorf("color no válido %q (use #rrggbb o 0-255)", s)
}

// autoTheme elige según los colores que soporta el terminal.
func autoTheme(ncolors int) string {
	switch {
	case ncolors >= 1<<24:
		return "turbo"
	case ncolors >= 256:
		return "xterm256"
	}
	return "ansi"
}

func findTheme(name string) *theme {
	for i := range themes {
		if themes[i].name == name {
			return &themes[i]
		}
	}
	return nil
}

// resolvePalette devuelve la paleta del tema (con los colores personalizados encima).
func resolvePalette(name string, ncolors int, overrides map[string]string) (palette, string, []string) {
	if name == "" {
		name = defaultTheme
	}
	real := name
	if name == "auto" {
		real = autoTheme(ncolors)
	}
	t := findTheme(real)
	var warns []string
	if t == nil {
		warns = append(warns, "tema desconocido: "+name)
		t = findTheme(autoTheme(ncolors))
		name = "auto"
	}
	p := t.pal
	for k, v := range overrides {
		slot := p.slot(strings.ToLower(k))
		if slot == nil {
			warns = append(warns, "color desconocido: "+k)
			continue
		}
		c, err := parseColor(v)
		if err != nil {
			warns = append(warns, k+": "+err.Error())
			continue
		}
		*slot = c
	}
	return p, name, warns
}

// ---- Configuración de usuario (tema elegido y colores propios) ----

type userCfg struct {
	Theme       string            `json:"theme,omitempty"`
	Window      int               `json:"window_min,omitempty"`
	NaviWarnOff bool              `json:"navidrome_warn_off,omitempty"`
	Colors      map[string]string `json:"colors,omitempty"`
}

func cfgPath() string {
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "plexmon", "config.json")
}

func loadUserCfg() userCfg {
	var u userCfg
	if p := cfgPath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &u)
		}
	}
	return u
}

func saveUserCfg(u userCfg) error {
	p := cfgPath()
	if p == "" {
		return fmt.Errorf("sin directorio de configuración")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(u, "", "  ")
	return os.WriteFile(p, b, 0o600)
}
