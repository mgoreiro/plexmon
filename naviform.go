// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
)

// naviForm: formulario de configuración de Navidrome (URL, usuario, contraseña).
type naviForm struct {
	kind   int // 0 Navidrome, 1 Telegram
	vals   [3][]rune
	focus  int // 0-2 campos, 3 Probar, 4 Guardar, 5 Cancelar
	msg    string
	ok     bool
	busy   bool
	rects  [3]rect
	cx, cy int
}

// naviTestEvent lleva a la interfaz el resultado de "Probar" (que corre en segundo plano).
type naviTestEvent struct {
	t   time.Time
	ok  bool
	msg string
}

func (e *naviTestEvent) When() time.Time { return e.t }

func (a *App) openNaviForm() {
	u := firstNonEmpty(a.cfg.NaviURL, "http://127.0.0.1:4533")
	a.form = &naviForm{vals: [3][]rune{[]rune(u), []rune(a.cfg.NaviUser), []rune(a.cfg.NaviPass)}}
	a.openDlg(dlgNaviForm)
}

// cleanNaviURL normaliza la URL ("" = desactivar). Añade http:// si falta el esquema.
func cleanNaviURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("URL no válida (ej.: http://127.0.0.1:4533)")
	}
	return strings.TrimRight(s, "/"), nil
}

// testNavidrome comprueba la conexión y las credenciales.
func testNavidrome(u, user, pass string) (bool, string) {
	if user == "" || pass == "" {
		return false, "Falta usuario o contraseña: solo se verían las conexiones TCP"
	}
	sn := NewNavidromeSource(u, user, pass).Poll()
	if !sn.Online {
		return false, "Error: " + firstNonEmpty(sn.Err, "sin respuesta")
	}
	return true, fmt.Sprintf("Conexión correcta: Navidrome %s, %d reproducción(es) ahora", sn.Version, len(sn.Sessions))
}

func (f *naviForm) fields() (u, user, pass string) {
	return string(f.vals[0]), strings.TrimSpace(string(f.vals[1])), string(f.vals[2])
}

func (a *App) formTest() {
	f := a.form
	if f.kind == 1 {
		a.tgTest()
		return
	}
	u, user, pass := f.fields()
	nu, err := cleanNaviURL(u)
	if err != nil || nu == "" {
		f.msg, f.ok = "Indique una URL válida para probar", false
		return
	}
	f.msg, f.ok, f.busy = "Probando...", true, true
	go func() {
		ok, msg := testNavidrome(nu, user, pass)
		_ = a.s.PostEvent(&naviTestEvent{t: time.Now(), ok: ok, msg: msg})
	}()
}

func (a *App) formSave() {
	f := a.form
	if f.kind == 1 {
		a.tgSave()
		return
	}
	u, user, pass := f.fields()
	nu, err := cleanNaviURL(u)
	if err != nil {
		f.msg, f.ok = err.Error(), false
		return
	}
	if a.cfg.Demo {
		f.msg, f.ok = "Modo demo: la configuración no se guarda", false
		return
	}
	written, note, err := saveNavidromeCfg(a.cfg.ConfigFile, nu, user, pass)
	if err != nil {
		f.msg, f.ok = "No se pudo guardar: "+err.Error(), false
		return
	}
	a.cfg.ConfigFile = written
	a.applyNavidrome(nu, user, pass)
	a.form = nil
	a.closeDlg()
	msg := "Navidrome guardado"
	switch {
	case nu == "":
		msg = "Navidrome desactivado y guardado"
	case user == "" || pass == "":
		msg = "Navidrome guardado (sin credenciales: solo conexiones)"
	}
	for _, v := range []string{"NAVIDROME_URL", "NAVIDROME_USER", "NAVIDROME_PASSWORD"} {
		if os.Getenv(v) != "" {
			msg += " · AVISO: " + v + " del entorno prevalece al arrancar"
			break
		}
	}
	if note != "" {
		msg += " · " + note
	} else {
		msg += " · " + written
	}
	a.flash = msg
	a.flashUntil = time.Now().Add(12 * time.Second)
}

func (a *App) formCancel() {
	a.form = nil
	a.closeDlg()
}

func (a *App) formPress(i int) {
	switch i {
	case 3:
		a.formTest()
	case 4:
		a.formSave()
	case 5:
		a.formCancel()
	}
}

func (a *App) formKey(e *tcell.EventKey) {
	f := a.form
	if f == nil {
		a.closeDlg()
		return
	}
	switch e.Key() {
	case tcell.KeyEsc:
		a.formCancel()
	case tcell.KeyTab, tcell.KeyDown:
		f.focus = (f.focus + 1) % 6
	case tcell.KeyBacktab, tcell.KeyUp:
		f.focus = (f.focus + 5) % 6
	case tcell.KeyLeft:
		if f.focus > 3 {
			f.focus--
		}
	case tcell.KeyRight:
		if f.focus >= 3 && f.focus < 5 {
			f.focus++
		}
	case tcell.KeyEnter:
		if f.focus < 3 {
			a.formSave()
		} else {
			a.formPress(f.focus)
		}
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if f.focus < 3 && len(f.vals[f.focus]) > 0 {
			f.vals[f.focus] = f.vals[f.focus][:len(f.vals[f.focus])-1]
		}
	case tcell.KeyCtrlU:
		if f.focus < 3 {
			f.vals[f.focus] = nil
		}
	case tcell.KeyRune:
		if f.focus < 3 {
			f.vals[f.focus] = append(f.vals[f.focus], e.Rune())
		} else if e.Rune() == ' ' {
			a.formPress(f.focus)
		}
	}
}

func (a *App) drawNaviForm(c *canvas) {
	f := a.form
	if f == nil {
		return
	}
	title := "Configurar Navidrome"
	labels := []string{"URL", "Usuario", "Contraseña"}
	masked := 2
	hints := []string{"Tab: campo · Intro: guardar · Esc: salir · vacía = desactivar"}
	w, h := min(66, a.W-2), 14
	if f.kind == 1 {
		title = "Configurar bot de Telegram"
		labels = []string{"Token del bot", "Chat IDs", "Informes"}
		masked = 0
		hints = []string{"Informes: horario [período] [grafica]; separados por ;",
			"Ej.: 08:00 24h grafica; lun 09:00 7d; cada 6h",
			"Tab: campo · Intro: guardar · Esc: salir · /id al bot da el Chat ID"}
		w, h = min(78, a.W-2), 17
	}
	r := a.dialogBox(c, w, h, title)
	lw := 16
	fx, fw := r.x+3+lw, w-3-lw-3
	for i, l := range labels {
		y := r.y + 2 + i*2
		c.str(r.x+3, y, l, stDlg)
		st := stText
		if f.focus == i {
			st = stSel
		}
		c.fill(rect{fx, y, fw, 1}, ' ', st)
		txt := f.vals[i]
		if i == masked {
			txt = []rune(strings.Repeat("*", len(txt)))
		}
		if len(txt) > fw-1 {
			txt = txt[len(txt)-(fw-1):]
		}
		c.str(fx, y, string(txt), st)
		f.rects[i] = rect{fx, y, fw, 1}
		if f.focus == i {
			f.cx, f.cy = fx+len(txt), y
		}
	}
	msgSt := sty(cRed, cLGray).Bold(true)
	if f.ok {
		msgSt = sty(cGreen, cLGray).Bold(true)
	}
	for i, l := range wrap(f.msg, w-6) {
		if i < 2 {
			c.str(r.x+3, r.y+8+i, l, msgSt)
		}
	}
	for i, hl := range hints {
		c.strMax(r.x+3, r.y+10+i, w-6, hl, sty(cDGray, cLGray), false)
	}
	by := r.y + h - 3
	a.buttons(c, r, by, []string{"Probar", "Guardar", "Cancelar"},
		[]func(){func() { a.formPress(3) }, func() { a.formPress(4) }, func() { a.formPress(5) }})
	if f.focus >= 3 && f.focus-3 < len(a.dlgBtns) {
		c.put(a.dlgBtns[f.focus-3].r.x-1, by, '►', stDlg.Bold(true))
	}
}

// ---- Aviso de arranque ----

func (a *App) warnKey(e *tcell.EventKey) {
	switch e.Key() {
	case tcell.KeyEnter:
		a.openNaviForm()
	case tcell.KeyEsc:
		a.closeDlg()
	case tcell.KeyRune:
		switch lower(e.Rune()) {
		case 'c':
			a.openNaviForm()
		case 'm':
			a.closeDlg()
		case 'n':
			a.naviWarnOff()
		}
	}
}

func (a *App) naviWarnOff() {
	a.user.NaviWarnOff = true
	_ = saveUserCfg(a.user)
	a.closeDlg()
}

func (a *App) drawNaviWarn(c *canvas) {
	w := min(68, a.W-2)
	msg := "Navidrome no está configurado (ni en plexmon.json ni en NAVIDROME_URL): no se monitorizarán sus reproducciones ni su tráfico."
	if a.naviIssue() == "creds" {
		msg = "Navidrome está configurado sin usuario o contraseña: solo se verán sus conexiones TCP, no las reproducciones."
	}
	lines := wrap(msg, w-6)
	cfgLine := "Configuración: " + firstNonEmpty(a.cfg.ConfigFile, "(no se ha encontrado ningún plexmon.json)")
	h := len(lines) + 9
	r := a.dialogBox(c, w, h, "Aviso: Navidrome")
	y := r.y + 2
	for _, l := range lines {
		c.str(r.x+3, y, l, stDlg)
		y++
	}
	y++
	c.strMax(r.x+3, y, w-6, cfgLine, sty(cDGray, cLGray), false)
	a.buttons(c, r, r.y+h-3, []string{"Configurar", "Más tarde", "No avisar más"},
		[]func(){a.openNaviForm, a.closeDlg, a.naviWarnOff})
}
