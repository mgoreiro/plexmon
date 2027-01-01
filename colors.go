// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"math"
	"sync"

	"github.com/gdamore/tcell/v2"
)

// Contraste y legibilidad (WCAG 2.x): se usa para diseñar los temas y, sobre todo, para que ninguna
// combinación de texto y fondo —ni las de un tema ni las de los colores personalizados del usuario—
// quede ilegible: si una no llega al mínimo, se oscurece o aclara el color del texto.

const minTextContrast = 4.5

func colorRGB(c tcell.Color) (r, g, b float64, ok bool) {
	if !c.Valid() {
		return 0, 0, 0, false
	}
	h := c.Hex()
	if h < 0 {
		return 0, 0, 0, false
	}
	return float64(h>>16&0xff) / 255, float64(h>>8&0xff) / 255, float64(h&0xff) / 255, true
}

func lin(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func lumRGB(r, g, b float64) float64 { return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b) }

func colorLum(c tcell.Color) (float64, bool) {
	r, g, b, ok := colorRGB(c)
	if !ok {
		return 0, false
	}
	return lumRGB(r, g, b), true
}

// contrast devuelve la razón de contraste (1 a 21) entre dos colores; 0 si alguno no tiene valor RGB conocido.
func contrast(a, b tcell.Color) float64 {
	la, ok1 := colorLum(a)
	lb, ok2 := colorLum(b)
	if !ok1 || !ok2 {
		return 0
	}
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func mix(r, g, b, tr, tg, tb, t float64) tcell.Color {
	f := func(a, z float64) int32 { return int32(math.Round((a + (z-a)*t) * 255)) }
	return rgb(f(r, tr), f(g, tg), f(b, tb))
}

// ensureContrast devuelve fg tal cual si se lee sobre bg; si no, el color más cercano (hacia negro o
// blanco, el que más contraste permita) que alcance el mínimo.
func ensureContrast(fg, bg tcell.Color, min float64) tcell.Color {
	if c := contrast(fg, bg); c == 0 || c >= min {
		return fg
	}
	r, g, b, _ := colorRGB(fg)
	dark, light := mix(r, g, b, 0, 0, 0, 1), mix(r, g, b, 1, 1, 1, 1)
	target := dark
	if contrast(light, bg) > contrast(dark, bg) {
		target = light
	}
	tr, tg, tb, _ := colorRGB(target)
	for t := 0.05; t <= 1.0001; t += 0.05 {
		if c := mix(r, g, b, tr, tg, tb, t); contrast(c, bg) >= min {
			return c
		}
	}
	return target
}

// monoLum construye un color del mismo matiz que (r,g,b) (0-255) con la luminancia relativa indicada
// (o la máxima que dé el matiz si se pide más).
func monoLum(r, g, b, target float64) tcell.Color {
	if target <= 0 {
		return rgb(0, 0, 0)
	}
	at := func(f float64) float64 { return lumRGB(r/255*f, g/255*f, b/255*f) }
	if at(1) <= target {
		return rgb(int32(r), int32(g), int32(b))
	}
	lo, hi := 0.0, 1.0
	for i := 0; i < 40; i++ {
		mid := (lo + hi) / 2
		if at(mid) < target {
			lo = mid
		} else {
			hi = mid
		}
	}
	return rgb(int32(math.Round(r*hi)), int32(math.Round(g*hi)), int32(math.Round(b*hi)))
}

// ---- Caché de estilos con contraste garantizado ----

var (
	styMu    sync.Mutex
	styCache = map[[2]tcell.Color]tcell.Style{}
)

func resetStyleCache() {
	styMu.Lock()
	styCache = map[[2]tcell.Color]tcell.Style{}
	styMu.Unlock()
}

// sty: estilo de texto; el color del texto se corrige si no se lee sobre el fondo.
func sty(fg, bg tcell.Color) tcell.Style {
	k := [2]tcell.Color{fg, bg}
	styMu.Lock()
	defer styMu.Unlock()
	if st, ok := styCache[k]; ok {
		return st
	}
	st := styRaw(ensureContrast(fg, bg, minTextContrast), bg)
	styCache[k] = st
	return st
}

// styRaw: estilo sin corrección (cuadrícula, sombras y otros elementos decorativos).
func styRaw(fg, bg tcell.Color) tcell.Style {
	return tcell.StyleDefault.Foreground(fg).Background(bg)
}
