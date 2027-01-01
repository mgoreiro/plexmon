// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
)

// updateEvent lleva a la interfaz el avance de la búsqueda/instalación desde segundo plano.
type updateEvent struct {
	t         time.Time
	daemonOK  bool // el daemon se reinició bien
	msg       string
	ok        bool
	done      bool // terminó (bien o mal)
	installed bool // el binario se ha sustituido
	latest    string
}

func (e *updateEvent) When() time.Time { return e.t }

type updateDlg struct {
	msg       string
	ok        bool
	busy      bool
	installed bool
	latest    string
	daemonOK  bool
}

func (a *App) openUpdateDlg() {
	a.upd = &updateDlg{msg: "Pulsa B para buscar la última versión e instalarla."}
	a.openDlg(dlgUpdate)
}

// updateDo busca la última release y, si es posterior a la actual, la descarga, verifica e instala.
func (a *App) updateDo() {
	d := a.upd
	if d == nil || d.busy {
		return
	}
	if a.cfg.Demo {
		d.msg, d.ok = "Modo demo: no se actualiza", false
		return
	}
	d.busy, d.ok, d.installed = true, true, false
	d.msg = "Buscando actualizaciones..."
	dir := dataDirFor(a.cfg.DataDir, true)
	post := func(e *updateEvent) {
		e.t = time.Now()
		_ = a.s.PostEvent(e)
	}
	go func() {
		rel, err := checkUpdate()
		if err != nil {
			post(&updateEvent{msg: err.Error(), done: true})
			return
		}
		if !newerVersion(rel.Tag, version) {
			post(&updateEvent{msg: "Ya tienes la última versión (" + version + ").", ok: true, done: true, latest: rel.Tag})
			return
		}
		post(&updateEvent{msg: "Descargando " + rel.Tag + "...", ok: true, latest: rel.Tag})
		bin, err := fetchBinary(rel)
		if err != nil {
			post(&updateEvent{msg: err.Error(), done: true, latest: rel.Tag})
			return
		}
		msg, err := installUpdate(bin, rel.Tag, dir)
		if err != nil {
			post(&updateEvent{msg: err.Error(), done: true, latest: rel.Tag})
			return
		}
		post(&updateEvent{msg: msg, ok: true, done: true, installed: true, latest: rel.Tag})
	}()
}

func (a *App) onUpdateEvent(e *updateEvent) {
	d := a.upd
	if d == nil {
		if e.done {
			a.flash, a.flashUntil = e.msg, time.Now().Add(8*time.Second)
		}
		return
	}
	d.msg, d.ok, d.latest = e.msg, e.ok, firstNonEmpty(e.latest, d.latest)
	if e.daemonOK {
		d.daemonOK = true
	}
	if e.done {
		d.busy, d.installed = false, e.installed
	}
}

// updateRestartDaemon reinicia el servicio para que arranque con el binario nuevo.
func (a *App) updateRestartDaemon() {
	d := a.upd
	if d == nil || d.busy || !d.installed {
		return
	}
	d.busy, d.ok, d.msg = true, true, "Reiniciando el daemon..."
	cfg := a.cfg
	go func() {
		msg, err := daemonAction(cfg, "restart")
		ev := &updateEvent{t: time.Now(), msg: msg, ok: err == nil, done: true, installed: true}
		if err != nil {
			ev.msg = err.Error()
		} else {
			ev.msg, ev.daemonOK = "Daemon reiniciado. Pulsa T para reabrir la TUI con la versión nueva.", true
		}
		_ = a.s.PostEvent(ev)
	}()
}

// updateReopen cierra la TUI y la vuelve a ejecutar con el binario nuevo (sin salir del terminal).
func (a *App) updateReopen() {
	d := a.upd
	if d == nil || d.busy || !d.installed {
		return
	}
	a.reexec, a.quit = true, true
}

func (a *App) closeUpdateDlg() {
	a.upd = nil
	a.closeDlg()
}

func (a *App) updateKey(e *tcell.EventKey) {
	switch e.Key() {
	case tcell.KeyEsc:
		a.closeUpdateDlg()
	case tcell.KeyEnter:
		a.updateDo()
	case tcell.KeyRune:
		switch lower(e.Rune()) {
		case 'b':
			a.updateDo()
		case 'd':
			a.updateRestartDaemon()
		case 't':
			a.updateReopen()
		case 'c':
			a.closeUpdateDlg()
		}
	}
}

func (a *App) drawUpdate(c *canvas) {
	w, h := min(76, a.W-2), 15
	r := a.dialogBox(c, w, h, "Buscar actualizaciones")
	d := a.upd
	if d == nil {
		return
	}
	dim := sty(cDGray, cLGray)
	row := r.y + 2
	line := func(k, v string, st tcell.Style) {
		c.str(r.x+3, row, k, stDlg)
		c.strMax(r.x+16, row, w-19, v, st, false)
		row++
	}
	line("En ejecución", version, stDlg)
	if d.installed {
		line("Instalada", strings.TrimPrefix(d.latest, "v")+" (reabre la TUI y reinicia el daemon)", sty(cGreen, cLGray).Bold(true))
	} else {
		line("Última versión", firstNonEmpty(strings.TrimPrefix(d.latest, "v"), "-"), stDlg)
	}
	line("Origen", "github.com/"+updateRepo+" (HTTPS, suma SHA-256 verificada)", dim)
	msgSt := sty(cRed, cLGray).Bold(true)
	if d.ok {
		msgSt = sty(cGreen, cLGray).Bold(true)
	}
	for i, l := range wrap(d.msg, w-6) {
		if i < 5 {
			c.str(r.x+3, r.y+7+i, l, msgSt)
		}
	}
	hint := "B: buscar e instalar · Esc: cerrar"
	if d.installed {
		hint = "D: reiniciar el daemon · T: reabrir la TUI · Esc: cerrar"
	}
	c.strMax(r.x+3, r.y+h-4, w-6, hint, dim, false)
	labels := []string{"Reiniciar daemon", "Reabrir TUI", "Cerrar"}
	acts := []func(){a.updateRestartDaemon, a.updateReopen, a.closeUpdateDlg}
	if !d.installed {
		labels, acts = []string{"Buscar e instalar", "Cerrar"}, []func(){a.updateDo, a.closeUpdateDlg}
	}
	a.buttons(c, r, r.y+h-3, labels, acts)
}
