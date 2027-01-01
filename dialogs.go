// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
)

const (
	appAuthor = "Miguel Gonzalez Oreiro"
	appEmail  = "mgoreiro@gmail.com"
	repoURL   = "https://github.com/mgoreiro/plexmon"
)

//go:embed LICENSE
var licenseText string

const appDesc = "Monitor en tiempo real para Plex Media Server. Muestra el estado del servidor, " +
	"las reproducciones activas (usuario, cliente, modo directo o transcodificado, bitrate y progreso), " +
	"las conexiones TCP al puerto de Plex y una gráfica del tráfico LAN/WAN con ventanas de 1 minuto a 30 días (historial persistente con el daemon). Monitoriza también Navidrome. " +
	"Funciona en macOS (Intel y ARM) y Linux, en un único binario sin dependencias."

const licenseNotice = "Software libre: puede redistribuirlo y modificarlo según los términos de la " +
	"GNU GPL v3 o posterior. Se distribuye SIN NINGUNA GARANTÍA."

var keyLines = []string{
	"Tab / F6      cambiar de ventana",
	"↑ ↓ PgUp PgDn mover selección",
	"F5            ampliar / restaurar",
	"1-9 0 d m +-  ventana de la gráfica (1 min - 30 d)",
	"s             servicio en la gráfica (Plex / Navidrome)",
	"F2  pausar    F3  refrescar ahora",
	"F4  daemon    F7  Telegram    F9  Navidrome",
	"F8  tema      Ctrl-U  buscar actualizaciones",
	"Ctrl-R        recursos del servidor (CPU, RAM, disco)",
	"F10 menú",
	"Alt-X / q     salir",
}

const (
	dlgAbout = iota
	dlgKeys
	dlgLicense
	dlgNaviWarn
	dlgNaviForm
	dlgDaemon
	dlgUpdate
	dlgSys
)

func (a *App) openDlg(kind int) {
	a.dlg, a.dlgKind, a.licTop, a.menuOpen = true, kind, 0, false
}

// wrap parte un texto en líneas de como mucho w runas, respetando saltos y sangrías.
func wrap(s string, w int) []string {
	var out []string
	for _, ln := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		rs := []rune(ln)
		if len(rs) <= w {
			out = append(out, ln)
			continue
		}
		indent := ""
		for _, r := range ln {
			if r != ' ' {
				break
			}
			indent += " "
		}
		cur := ""
		for _, word := range strings.Fields(ln) {
			switch {
			case cur == "":
				cur = indent + word
			case len([]rune(cur))+1+len([]rune(word)) <= w:
				cur += " " + word
			default:
				out = append(out, cur)
				cur = indent + word
			}
		}
		if cur != "" {
			out = append(out, cur)
		}
	}
	return out
}

func (a *App) dialogBox(c *canvas, w, h int, title string) rect {
	r := rect{(a.W - w) / 2, max(1, (a.H-h)/2), w, h}
	c.fill(r, ' ', stDlg)
	c.frame(r, stDlg.Bold(true), true)
	t := " " + title + " "
	c.str(r.x+(w-len([]rune(t)))/2, r.y, t, stDlg)
	c.shadow(r)
	return r
}

// buttons dibuja botones centrados en la fila y y registra sus zonas de clic.
func (a *App) buttons(c *canvas, r rect, y int, labels []string, acts []func()) {
	total := -2
	for _, l := range labels {
		total += hotLen(l) + 4 + 1 + 2
	}
	x := r.x + (r.w-total)/2
	for i, l := range labels {
		br := c.button(x, y, l)
		a.dlgBtns = append(a.dlgBtns, hit{br, acts[i]})
		x += br.w + 1 + 2
	}
}

func (a *App) closeDlg() { a.dlg = false }

func (a *App) drawDialog(c *canvas) {
	a.dlgBtns = a.dlgBtns[:0]
	switch a.dlgKind {
	case dlgKeys:
		a.drawKeys(c)
	case dlgLicense:
		a.drawLicense(c)
	case dlgNaviWarn:
		a.drawNaviWarn(c)
	case dlgNaviForm:
		a.drawNaviForm(c)
	case dlgDaemon:
		a.drawDaemon(c)
	case dlgUpdate:
		a.drawUpdate(c)
	case dlgSys:
		a.drawSys(c)
	default:
		a.drawAbout(c)
	}
}

func (a *App) drawAbout(c *canvas) {
	w := min(68, a.W-2)
	body := wrap(appDesc, w-6)
	notice := wrap(licenseNotice, w-6)
	info := []string{
		"Autor        " + appAuthor,
		"Correo       " + appEmail,
		"Repositorio  " + repoURL,
		"Licencia     GPL-3.0-or-later",
	}
	h := len(body) + len(info) + len(notice) + 8
	r := a.dialogBox(c, w, h, "Plex Monitor v"+version)
	y := r.y + 2
	for _, l := range body {
		c.str(r.x+3, y, l, stDlg)
		y++
	}
	y++
	for _, l := range info {
		c.str(r.x+3, y, l[:13], sty(cBlue, cLGray).Bold(true))
		c.strMax(r.x+3+13, y, w-6-13, l[13:], stDlg, false)
		y++
	}
	y++
	for _, l := range notice {
		c.str(r.x+3, y, l, stDlg)
		y++
	}
	y++
	a.buttons(c, r, y,
		[]string{"~L~icencia", "~T~eclas", "~A~ceptar"},
		[]func(){func() { a.openDlg(dlgLicense) }, func() { a.openDlg(dlgKeys) }, a.closeDlg})
}

func (a *App) drawKeys(c *canvas) {
	lines := append([]string{}, keyLines...)
	lines = append(lines, "", "Tema: "+a.theme+"  (F8 cambia)")
	if p := cfgPath(); p != "" {
		lines = append(lines, "Config: "+trunc(p, 46))
	}
	for _, wn := range a.warns {
		lines = append(lines, "! "+trunc(wn, 50))
	}
	w := min(56, a.W-2)
	r := a.dialogBox(c, w, len(lines)+6, "Teclas y configuración")
	for i, l := range lines {
		c.strMax(r.x+3, r.y+2+i, w-6, l, stDlg, false)
	}
	a.buttons(c, r, r.y+r.h-3, []string{"~A~ceptar"}, []func(){a.closeDlg})
}

func (a *App) licenseLines(w int) []string {
	if a.licW != w || a.licLines == nil {
		a.licLines, a.licW = wrap(licenseText, w), w
	}
	return a.licLines
}

func (a *App) drawLicense(c *canvas) {
	w := min(84, a.W-2)
	h := a.H - 3
	r := a.dialogBox(c, w, h, "Licencia GNU GPL v3")
	lines := a.licenseLines(w - 4)
	vis := h - 4
	a.licTop = max(0, min(a.licTop, len(lines)-vis))
	for i := 0; i < vis && a.licTop+i < len(lines); i++ {
		c.strMax(r.x+2, r.y+1+i, w-4, lines[a.licTop+i], stDlg, false)
	}
	if len(lines) > vis { // barra de desplazamiento
		for i := 0; i < vis; i++ {
			c.put(r.x+w-1, r.y+1+i, '▒', stDlg)
		}
		c.put(r.x+w-1, r.y+1+a.licTop*(vis-1)/max(1, len(lines)-vis), '■', stDlg.Bold(true))
	}
	pct := 100
	if len(lines) > vis {
		pct = a.licTop * 100 / (len(lines) - vis)
	}
	c.strMax(r.x+2, r.y+h-2, w-4,
		fmt.Sprintf("↑↓ PgUp PgDn Inicio Fin: desplazar · Esc: cerrar · %3d%%", pct), stDlg, false)
}

func (a *App) dlgKey(e *tcell.EventKey) {
	switch a.dlgKind {
	case dlgNaviForm:
		a.formKey(e)
		return
	case dlgNaviWarn:
		a.warnKey(e)
		return
	case dlgDaemon:
		a.daemonKey(e)
		return
	case dlgUpdate:
		a.updateKey(e)
		return
	case dlgSys:
		a.sysKey(e)
		return
	}
	if a.dlgKind == dlgLicense {
		switch e.Key() {
		case tcell.KeyEnter, tcell.KeyEsc:
			a.closeDlg()
		case tcell.KeyUp:
			a.licTop--
		case tcell.KeyDown:
			a.licTop++
		case tcell.KeyPgUp:
			a.licTop -= 10
		case tcell.KeyPgDn:
			a.licTop += 10
		case tcell.KeyHome:
			a.licTop = 0
		case tcell.KeyEnd:
			a.licTop = 1 << 20
		case tcell.KeyRune:
			if e.Rune() == 'q' || e.Rune() == ' ' {
				a.closeDlg()
			}
		}
		a.licTop = max(0, a.licTop)
		return
	}
	switch e.Key() {
	case tcell.KeyEnter, tcell.KeyEsc:
		a.closeDlg()
	case tcell.KeyRune:
		r := lower(e.Rune())
		switch {
		case r == 'a' || r == ' ':
			a.closeDlg()
		case r == 'l' && a.dlgKind == dlgAbout:
			a.openDlg(dlgLicense)
		case r == 't' && a.dlgKind == dlgAbout:
			a.openDlg(dlgKeys)
		}
	}
}
