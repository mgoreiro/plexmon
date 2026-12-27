// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

var (
	chBG    = color.RGBA{26, 27, 38, 255}
	chGrid  = color.RGBA{70, 80, 110, 255}
	chText  = color.RGBA{220, 223, 228, 255}
	chDim   = color.RGBA{150, 156, 180, 255}
	chLAN   = color.RGBA{158, 206, 106, 255}
	chWAN   = color.RGBA{224, 175, 104, 255}
	chFrame = color.RGBA{86, 95, 137, 255}
)

// asciiFold sustituye lo que la fuente básica (solo ASCII) no puede dibujar.
func asciiFold(s string) string {
	r := strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n",
		"Á", "A", "É", "E", "Í", "I", "Ó", "O", "Ú", "U", "Ñ", "N", "·", "-", "—", "-", "–", "-", "…", "...")
	var b strings.Builder
	for _, ch := range r.Replace(s) {
		if ch < 32 || ch > 126 {
			ch = '?'
		}
		b.WriteRune(ch)
	}
	return b.String()
}

func drawText(img *image.RGBA, x, y int, s string, c color.Color) int {
	s = asciiFold(s)
	d := &font.Drawer{Dst: img, Src: image.NewUniform(c), Face: basicfont.Face7x13, Dot: fixed.P(x, y)}
	d.DrawString(s)
	return d.Dot.X.Round()
}

func textW(s string) int { return len([]rune(asciiFold(s))) * 7 }

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.Color) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.Set(x, y, c)
		}
	}
}

// renderChart dibuja una gráfica apilada LAN/WAN (bytes/s medios por columna) y la devuelve como PNG.
func renderChart(title, caption string, lan, wan []float64, from, to time.Time) ([]byte, error) {
	const W, H = 960, 400
	const ml, mr, mt, mb = 74, 20, 48, 52
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	fillRect(img, 0, 0, W, H, chBG)
	n := len(lan)
	if n == 0 {
		return nil, fmt.Errorf("sin datos")
	}
	pw, ph := W-ml-mr, H-mt-mb
	colW := max(1, pw/n)
	pw = colW * n

	peak := 0.0
	for i := range lan {
		peak = max(peak, (lan[i]+wan[i])*8/1e6)
	}
	top := niceMax(peak * 1.05)

	// Título y leyenda
	drawText(img, ml, 22, title, chText)
	drawText(img, ml+1, 22, title, chText) // negrita simulada
	x := ml + textW(title) + 24
	fillRect(img, x, 13, x+9, 22, chLAN)
	x = drawText(img, x+14, 22, "LAN", chDim)
	fillRect(img, x+14, 13, x+23, 22, chWAN)
	drawText(img, x+28, 22, "WAN", chDim)
	if caption != "" {
		drawText(img, ml, 40, caption, chDim)
	}

	// Rejilla y eje Y
	for i := 0; i <= 4; i++ {
		y := mt + ph - ph*i/4
		for xx := ml; xx < ml+pw; xx++ {
			img.Set(xx, y, chGrid)
		}
		lbl := fmt.Sprintf("%.4g Mb/s", top*float64(i)/4)
		drawText(img, ml-8-textW(lbl), y+4, lbl, chDim)
	}
	// Barras
	scale := float64(ph) / top
	for i := 0; i < n; i++ {
		l := int(lan[i] * 8 / 1e6 * scale)
		t := int((lan[i] + wan[i]) * 8 / 1e6 * scale)
		x0 := ml + i*colW
		fillRect(img, x0, mt+ph-l, x0+colW, mt+ph, chLAN)
		fillRect(img, x0, mt+ph-t, x0+colW, mt+ph-l, chWAN)
	}
	// Marco y eje X
	for xx := ml; xx <= ml+pw; xx++ {
		img.Set(xx, mt+ph, chFrame)
	}
	for yy := mt; yy <= mt+ph; yy++ {
		img.Set(ml, yy, chFrame)
	}
	layout := "15:04"
	if to.Sub(from) > 30*time.Hour {
		layout = "02/01 15:04"
	}
	drawLabel := func(t time.Time, cx int) {
		s := t.Format(layout)
		xx := min(max(cx-textW(s)/2, 2), W-textW(s)-2)
		drawText(img, xx, mt+ph+18, s, chDim)
	}
	drawLabel(from, ml)
	drawLabel(from.Add(to.Sub(from)/2), ml+pw/2)
	drawLabel(to, ml+pw)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
