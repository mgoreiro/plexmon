// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
)

// daemonEvent lleva a la interfaz el estado del daemon (o el resultado de una acción) desde segundo plano.
type daemonEvent struct {
	t      time.Time
	st     *DaemonStatus // estado actualizado (nil si solo es un mensaje)
	msg    string
	ok     bool
	action bool // true: fin de una acción iniciar/parar/reiniciar
}

func (e *daemonEvent) When() time.Time { return e.t }

type daemonDlg struct {
	msg  string
	ok   bool
	busy bool
}

func (a *App) openDaemonDlg() {
	a.dmn = &daemonDlg{}
	a.openDlg(dlgDaemon)
	a.refreshDaemon()
}

// refreshDaemon consulta el estado en segundo plano (los gestores de servicio pueden tardar).
func (a *App) refreshDaemon() {
	if a.dmnBusy || a.s == nil {
		return
	}
	a.dmnBusy = true
	a.dmnAt = time.Now()
	cfg := a.cfg
	go func() {
		st := daemonStatus(cfg)
		_ = a.s.PostEvent(&daemonEvent{t: time.Now(), st: &st})
	}()
}

// tickDaemon: refresco periódico (2 s con el diálogo abierto, 15 s si no).
func (a *App) tickDaemon() {
	every := 15 * time.Second
	if a.dlg && a.dlgKind == dlgDaemon {
		every = 2 * time.Second
	}
	if time.Since(a.dmnAt) >= every {
		a.refreshDaemon()
	}
}

func (a *App) daemonDo(act string) {
	d := a.dmn
	if d == nil || d.busy {
		return
	}
	if a.cfg.Demo {
		d.msg, d.ok = "Modo demo: el daemon no se controla", false
		return
	}
	d.busy, d.ok = true, true
	d.msg = map[string]string{"start": "Arrancando...", "stop": "Parando...", "restart": "Reiniciando..."}[act]
	cfg := a.cfg
	go func() {
		msg, err := daemonAction(cfg, act)
		ev := &daemonEvent{t: time.Now(), msg: msg, ok: err == nil, action: true}
		if err != nil {
			ev.msg = err.Error()
		}
		_ = a.s.PostEvent(ev)
	}()
}

func (a *App) onDaemonEvent(e *daemonEvent) {
	if e.st != nil {
		a.dmnSt, a.dmnBusy, a.dmnHave = *e.st, false, true
	}
	if e.action {
		if a.dmn != nil {
			a.dmn.busy, a.dmn.msg, a.dmn.ok = false, e.msg, e.ok
		} else {
			a.flash, a.flashUntil = e.msg, time.Now().Add(6*time.Second)
		}
		a.dmnAt = time.Time{} // fuerza una nueva consulta
		a.refreshDaemon()
	}
}

func (a *App) daemonKey(e *tcell.EventKey) {
	switch e.Key() {
	case tcell.KeyEsc, tcell.KeyEnter:
		a.dmn = nil
		a.closeDlg()
	case tcell.KeyRune:
		switch lower(e.Rune()) {
		case 'i':
			a.daemonDo("start")
		case 'p':
			a.daemonDo("stop")
		case 'r':
			a.daemonDo("restart")
		case 'a':
			a.dmnAt = time.Time{}
			a.refreshDaemon()
		case 'c':
			a.dmn = nil
			a.closeDlg()
		}
	}
}

// daemonSummary: texto corto para la ventana Servidor ("● activo (pid 123)").
func (a *App) daemonSummary() (string, tcell.Style) {
	if !a.dmnHave {
		return "… consultando", stDim
	}
	s := a.dmnSt
	switch {
	case s.Running && s.PID > 0:
		return fmt.Sprintf("● activo (pid %d)", s.PID), stOK
	case s.Running:
		return "● activo", stOK
	case s.Installed:
		return "○ parado (F4)", stWarn
	}
	return "○ no instalado (F4)", stWarn
}

func (a *App) drawDaemon(c *canvas) {
	w, h := min(74, a.W-2), 18
	r := a.dialogBox(c, w, h, "Daemon")
	d := a.dmn
	if d == nil {
		return
	}
	row := r.y + 2
	line := func(k, v string, st tcell.Style) {
		c.str(r.x+3, row, k, stDlg)
		c.strMax(r.x+16, row, w-19, v, st, false)
		row++
	}
	dim := sty(cDGray, cLGray)
	wrapLine := func(k, v string, maxLines int, st tcell.Style) {
		ls := wrap(v, w-19)
		for i, l := range ls {
			if i >= maxLines {
				break
			}
			key := ""
			if i == 0 {
				key = k
			}
			line(key, l, st)
		}
	}
	if !a.dmnHave {
		line("Estado", "consultando...", dim)
	} else {
		s := a.dmnSt
		state, st := "○ parado", sty(cRed, cLGray).Bold(true)
		if s.Running {
			state, st = "● en ejecución", sty(cGreen, cLGray).Bold(true)
			if s.PID > 0 {
				state += fmt.Sprintf(" (pid %d)", s.PID)
			}
			if s.HaveInfo && !s.Info.Started.IsZero() && s.Info.alive(time.Now()) {
				state += " desde " + fmtSpan(time.Since(s.Info.Started))
			}
		}
		line("Estado", state, st)
		mode := map[string]string{"launchd": "servicio launchd (LaunchAgent)", "systemd": "servicio systemd", "manual": "proceso propio (sin servicio instalado)"}[s.Mode]
		line("Gestión", mode, stDlg)
		if s.HaveInfo {
			line("Versión", s.Info.Version+" · servicios: "+strings.Join(labelsOf(s.Info.Services), ", "), stDlg)
			wrapLine("Telegram", firstNonEmpty(s.Info.Telegram, "-"), 2, stDlg)
			if len(s.Info.Problems) > 0 {
				line("Problemas", strings.Join(s.Info.Problems, " · "), sty(cRed, cLGray))
			}
			if !s.Running || !s.Info.alive(time.Now()) {
				line("Último dato", "hace "+fmtSpan(time.Since(s.Info.Updated)), dim)
			}
		} else {
			line("Detalle", firstNonEmpty(s.Detail, "sin fichero de estado (daemon.json) legible"), dim)
		}
		if s.Mode == "manual" {
			line("Instalar", "contrib/<sistema>/install-daemon.sh para dejarlo como servicio", dim)
		}
	}
	msgSt := sty(cRed, cLGray).Bold(true)
	if d.ok {
		msgSt = sty(cGreen, cLGray).Bold(true)
	}
	for i, l := range wrap(d.msg, w-6) {
		if i < 3 {
			c.str(r.x+3, r.y+h-7+i, l, msgSt)
		}
	}
	c.strMax(r.x+3, r.y+h-4, w-6, "I: iniciar · P: parar · R: reiniciar · A: actualizar · Esc: cerrar", dim, false)
	a.buttons(c, r, r.y+h-3, []string{"Iniciar", "Parar", "Reiniciar", "Actualizar", "Cerrar"},
		[]func(){func() { a.daemonDo("start") }, func() { a.daemonDo("stop") }, func() { a.daemonDo("restart") },
			func() { a.dmnAt = time.Time{}; a.refreshDaemon() }, func() { a.dmn = nil; a.closeDlg() }})
}

func labelsOf(svcs []string) []string {
	var out []string
	for _, s := range svcs {
		out = append(out, firstNonEmpty(svcLabel[s], s))
	}
	return out
}
