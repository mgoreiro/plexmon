// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"math"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// Cada tema debe dar texto legible en todas las combinaciones que usa la interfaz y barras de selección
// visibles frente al fondo que tienen alrededor.
func TestThemesReadable(t *testing.T) {
	type pair struct {
		name    string
		fg, bg  func(p palette) tcell.Color
		min     float64
		barBg   bool // comparación de fondos (barras), no de texto
		fgIsBar bool
	}
	c := func(f func(p palette) tcell.Color) func(p palette) tcell.Color { return f }
	black := c(func(p palette) tcell.Color { return p.black })
	blue := c(func(p palette) tcell.Color { return p.blue })
	green := c(func(p palette) tcell.Color { return p.green })
	cyan := c(func(p palette) tcell.Color { return p.cyan })
	red := c(func(p palette) tcell.Color { return p.red })
	lgray := c(func(p palette) tcell.Color { return p.lgray })
	dgray := c(func(p palette) tcell.Color { return p.dgray })
	lgreen := c(func(p palette) tcell.Color { return p.lgreen })
	lcyan := c(func(p palette) tcell.Color { return p.lcyan })
	lred := c(func(p palette) tcell.Color { return p.lred })
	yellow := c(func(p palette) tcell.Color { return p.yellow })
	white := c(func(p palette) tcell.Color { return p.white })

	pairs := []pair{
		{"menú/diálogo: negro sobre gris", black, lgray, 4.5, false, false},
		{"tecla rápida roja sobre gris", red, lgray, 3, false, false},
		{"texto sobre barra verde (menú, botón)", black, green, 4.5, false, false},
		{"texto blanco en ventanas", white, blue, 4.5, false, false},
		{"etiquetas", lcyan, blue, 4.5, false, false},
		{"estado OK", lgreen, blue, 4.5, false, false},
		{"avisos y cabeceras amarillas", yellow, blue, 4.5, false, false},
		{"errores", lred, blue, 4.5, false, false},
		{"texto atenuado", lgray, blue, 4.5, false, false},
		{"texto sobre la fila seleccionada", black, cyan, 4.5, false, false},
		{"azul sobre gris (escritorio)", blue, lgray, 4.5, false, false},
		{"ayudas atenuadas en diálogos", dgray, lgray, 3, false, false},
		// Barras: el fondo de la selección debe distinguirse del que la rodea.
		{"fila seleccionada frente a la ventana", cyan, blue, 2, true, false},
		{"opción de menú frente a la barra de menú", green, lgray, 1.3, true, false},
		{"botón frente al diálogo", green, lgray, 1.3, true, false},
	}
	for _, th := range themes {
		for _, p := range pairs {
			got := contrast(p.fg(th.pal), p.bg(th.pal))
			min := p.min
			if th.name == "ansi" { // los colores reales los decide el terminal
				min = math.Min(min, 2)
			}
			if got < min {
				t.Errorf("tema %s: %s: contraste %.2f (mínimo %.1f)", th.name, p.name, got, p.min)
			}
		}
	}
}

// Los colores personalizados (o un tema raro) nunca dejan el texto ilegible: sty los corrige.
func TestStyEnforcesContrast(t *testing.T) {
	resetStyleCache()
	yellow, cyan := rgb(255, 255, 85), rgb(0, 170, 170)
	fg, _, _ := sty(yellow, cyan).Decompose()
	if contrast(fg, cyan) < minTextContrast {
		t.Errorf("amarillo sobre cian sigue ilegible: %.2f", contrast(fg, cyan))
	}
	// Lo legible no se toca.
	white, blue := rgb(255, 255, 255), rgb(0, 0, 170)
	if fg, _, _ := sty(white, blue).Decompose(); fg != white {
		t.Error("cambió un color que ya se leía")
	}
	// Lo decorativo tampoco.
	if fg, _, _ := styRaw(rgb(10, 10, 60), blue).Decompose(); fg != rgb(10, 10, 60) {
		t.Error("styRaw no debe corregir")
	}
}

func TestEveryStyleReadableInEveryTheme(t *testing.T) {
	for _, th := range themes {
		setPalette(th.pal)
		for name, st := range map[string]tcell.Style{"stMenu": stMenu, "stMenuHot": stMenuHot, "stMenuSel": stMenuSel, "stText": stText,
			"stLabel": stLabel, "stOK": stOK, "stWarn": stWarn, "stBad": stBad, "stDim": stDim, "stHdr": stHdr, "stSel": stSel,
			"stFrame": stFrame, "stDlg": stDlg, "stBtn": stBtn, "stDesktop": stDesktop,
			"dlgOK": sty(cGreen, cLGray), "dlgBad": sty(cRed, cLGray), "dlgDim": sty(cDGray, cLGray), "btnHot": sty(cYellow, cGreen)} {
			fg, bg, _ := st.Decompose()
			if c := contrast(fg, bg); c != 0 && c < 3 {
				t.Errorf("tema %s: %s ilegible (contraste %.2f)", th.name, name, c)
			}
		}
	}
	setPalette(findTheme(defaultTheme).pal)
}
