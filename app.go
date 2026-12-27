// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
)

type winID int

const (
	wServer winID = iota
	wSessions
	wGraph
	wConns
	nWins
)

type Win struct {
	id       winID
	title    string
	r        rect
	sel, top int
}

type menuItem struct {
	label, key string
	act        func()
	sep        bool
}
type menuDef struct {
	title string
	items []menuItem
}
type hit struct {
	r   rect
	act func()
}

// Ventanas de tiempo predefinidas de la gráfica, en minutos.
var windows = []int{1, 5, 15, 30, 60, 120, 180}

type App struct {
	s        tcell.Screen
	cfg      Config
	W, H     int
	wins     [nWins]*Win
	focus    winID
	zoom     bool
	winIdx   int
	tr       *Traffic
	snap     Snapshot
	have     bool
	paused   bool
	started  time.Time
	first    map[string]time.Time
	conns    []ConnInfo
	byIP     map[string]string
	menus    []menuDef
	menuOpen bool
	menuIdx  int
	itemIdx  int
	menuX    []int
	dropR    rect
	dlg      bool
	dlgKind  int
	dlgBtns  []hit
	licTop   int
	licW     int
	licLines []string
	quit     bool
	poke     chan struct{}
	prevBtn  tcell.ButtonMask
	status   []hit
	user     userCfg
	theme    string
	warns    []string
}

func newApp(s tcell.Screen, cfg Config) *App {
	a := &App{s: s, cfg: cfg, tr: NewTraffic(), started: time.Now(),
		first: map[string]time.Time{}, byIP: map[string]string{},
		poke: make(chan struct{}, 1), focus: wSessions}
	titles := [nWins]string{"Servidor", "Sesiones activas", "Tráfico", "Conexiones TCP"}
	for i := range a.wins {
		a.wins[i] = &Win{id: winID(i), title: titles[i]}
	}
	a.menus = []menuDef{
		{"~A~rchivo", []menuItem{
			{label: "~P~ausar / continuar", key: "F2", act: a.togglePause},
			{label: "~R~efrescar ahora", key: "F3", act: a.refresh},
			{sep: true},
			{label: "~S~alir", key: "Alt-X", act: func() { a.quit = true }},
		}},
		{"~V~entana", []menuItem{
			{label: "~S~iguiente", key: "F6", act: func() { a.nextWin(1) }},
			{label: "~A~nterior", key: "S-Tab", act: func() { a.nextWin(-1) }},
			{label: "A~m~pliar / restaurar", key: "F5", act: func() { a.zoom = !a.zoom }},
		}},
		{"~G~ráfica", []menuItem{}},
		{"~T~ema", nil},
		{"A~y~uda", []menuItem{
			{label: "~T~eclas", act: func() { a.openDlg(dlgKeys) }},
			{label: "~L~icencia", act: func() { a.openDlg(dlgLicense) }},
			{label: "~A~cerca de...", key: "F1", act: func() { a.openDlg(dlgAbout) }},
		}},
	}
	a.user = loadUserCfg()
	a.winIdx = 1 // 5 minutos
	for i, m := range windows {
		if m == a.user.Window {
			a.winIdx = i
		}
	}
	a.rebuildGraphMenu()
	name := cfg.Theme
	if name == "" {
		name = a.user.Theme
	}
	a.applyTheme(name, false)
	return a
}

func (a *App) themeItems() []menuItem {
	names := []string{"auto"}
	labels := []string{"Auto (según terminal)"}
	for _, t := range themes {
		names = append(names, t.name)
		labels = append(labels, t.label)
	}
	var items []menuItem
	for i, n := range names {
		n := n
		mark := "  "
		if n == a.theme {
			mark = "• "
		}
		items = append(items, menuItem{
			label: fmt.Sprintf("~%d~ %s%s", i+1, mark, labels[i]),
			act:   func() { a.applyTheme(n, true) },
		})
	}
	return items
}

func (a *App) applyTheme(name string, save bool) {
	p, nm, warns := resolvePalette(name, a.s.Colors(), a.user.Colors)
	setPalette(p)
	a.theme, a.warns = nm, warns
	for i := range a.menus {
		if hotKey(a.menus[i].title) == 't' {
			a.menus[i].items = a.themeItems()
		}
	}
	if save {
		a.user.Theme = nm
		if err := saveUserCfg(a.user); err != nil {
			a.warns = append(a.warns, "no se pudo guardar: "+err.Error())
		}
	}
}

func (a *App) nextTheme() {
	order := []string{"auto"}
	for _, t := range themes {
		order = append(order, t.name)
	}
	for i, n := range order {
		if n == a.theme {
			a.applyTheme(order[(i+1)%len(order)], true)
			return
		}
	}
	a.applyTheme("auto", true)
}

func (a *App) togglePause() { a.paused = !a.paused }
func (a *App) refresh() {
	select {
	case a.poke <- struct{}{}:
	default:
	}
}
func (a *App) nextWin(d int) { a.focus = winID((int(a.focus) + d + int(nWins)) % int(nWins)) }
func fmtWindow(m int) string {
	if m >= 60 && m%60 == 0 {
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d min", m)
}

func (a *App) setWindow(i int) {
	a.winIdx = max(0, min(len(windows)-1, i))
	a.user.Window = windows[a.winIdx]
	_ = saveUserCfg(a.user)
	a.rebuildGraphMenu()
}

func (a *App) setScale(d int) { a.setWindow(a.winIdx + d) }

func (a *App) rebuildGraphMenu() {
	var items []menuItem
	for i, m := range windows {
		i, m := i, m
		mark := "  "
		if i == a.winIdx {
			mark = "• "
		}
		items = append(items, menuItem{
			label: fmt.Sprintf("~%d~ %s%s", i+1, mark, fmt.Sprintf("%d minutos", m)),
			act:   func() { a.setWindow(i) },
		})
	}
	items = append(items, menuItem{sep: true},
		menuItem{label: "~M~ás tiempo", key: "+", act: func() { a.setScale(1) }},
		menuItem{label: "M~e~nos tiempo", key: "-", act: func() { a.setScale(-1) }})
	for i := range a.menus {
		if hotKey(a.menus[i].title) == 'g' {
			a.menus[i].items = items
		}
	}
}

// ---- Datos ----

func (a *App) apply(sn Snapshot) {
	if a.paused {
		return
	}
	a.snap, a.have = sn, true
	if len(sn.BW) > 0 {
		a.tr.ApplyStats(sn.BW)
	} else {
		var lan, wan float64
		for _, s := range sn.Sessions {
			if s.State != "playing" && s.State != "buffering" {
				continue
			}
			if s.Local {
				lan += float64(s.Kbps) * 125
			} else {
				wan += float64(s.Kbps) * 125
			}
		}
		a.tr.ApplyFallback(sn.At.Unix(), lan, wan)
	}
	a.byIP = map[string]string{}
	for _, s := range sn.Sessions {
		if s.Address != "" {
			a.byIP[s.Address] = s.User + "/" + s.Player
		}
	}
	seen := map[string]bool{}
	a.conns = append(a.conns[:0], sn.Conns...)
	for _, c := range a.conns {
		seen[c.Key] = true
		if _, ok := a.first[c.Key]; !ok {
			a.first[c.Key] = sn.At
		}
	}
	for k := range a.first {
		if !seen[k] {
			delete(a.first, k)
		}
	}
	sort.SliceStable(a.conns, func(i, j int) bool {
		if a.conns[i].Tx != a.conns[j].Tx {
			return a.conns[i].Tx > a.conns[j].Tx
		}
		return a.conns[i].IP < a.conns[j].IP
	})
}

// ---- Distribución ----

func (a *App) layout() {
	a.W, a.H = a.s.Size()
	dy, dh := 1, a.H-2
	if a.zoom {
		for _, w := range a.wins {
			w.r = rect{0, dy, a.W, dh}
		}
		return
	}
	sw := 38
	if a.W >= 120 {
		sw = 46
	}
	topH := 9
	if dh >= 26 {
		topH = 10
	}
	rest := dh - topH
	connH := max(5, rest*2/5)
	graphH := rest - connH
	a.wins[wServer].r = rect{0, dy, sw, topH}
	a.wins[wSessions].r = rect{sw, dy, a.W - sw, topH}
	a.wins[wGraph].r = rect{0, dy + topH, a.W, graphH}
	a.wins[wConns].r = rect{0, dy + topH + graphH, a.W, connH}
}

// ---- Dibujo ----

func (a *App) draw() {
	a.s.Clear()
	c := &canvas{a.s, rect{0, 0, a.W, a.H}}
	c.fill(rect{0, 0, a.W, a.H}, '░', stDesktop)
	if a.W < 60 || a.H < 16 {
		c.str(1, a.H/2, "Terminal demasiado pequeña (mín. 60x16)", stMenu)
		a.s.Show()
		return
	}
	for i := range a.wins {
		id := winID(i)
		if id != a.focus && !a.zoom {
			a.drawWindow(c, a.wins[i])
		}
	}
	a.drawWindow(c, a.wins[a.focus])
	a.drawMenuBar(c)
	a.drawStatus(c)
	if a.menuOpen {
		a.drawDropdown(c)
	}
	if a.dlg {
		a.drawDialog(c)
	}
	a.s.Show()
}

func (a *App) drawWindow(c *canvas, w *Win) {
	foc := a.focus == w.id
	fst := stFrame
	if foc {
		fst = stFrameAct
	}
	c.fill(w.r, ' ', stText)
	c.frame(w.r, fst, foc)
	t := " " + w.title + " "
	tx := w.r.x + (w.r.w-len([]rune(t)))/2
	if foc {
		c.str(tx, w.r.y, t, stTitleAct)
		c.str(w.r.x+w.r.w-5, w.r.y, "[", fst)
		arrow := "↑"
		if a.zoom {
			arrow = "↕"
		}
		c.str(w.r.x+w.r.w-4, w.r.y, arrow, stOK.Bold(true))
		c.str(w.r.x+w.r.w-3, w.r.y, "]", fst)
	} else {
		c.str(tx, w.r.y, t, stFrame)
	}
	cc := c.sub(inner(w.r))
	switch w.id {
	case wServer:
		a.drawServer(cc, w)
	case wSessions:
		a.drawSessions(cc, w)
	case wGraph:
		a.drawGraph(cc, w)
	case wConns:
		a.drawConns(cc, w)
	}
}

func (a *App) kv(c *canvas, x, y int, k, v string, vs tcell.Style) {
	c.str(x, y, k, stLabel)
	c.str(x+10, y, v, vs)
}

func (a *App) drawServer(c *canvas, w *Win) {
	in := inner(w.r)
	x, y := in.x+1, in.y
	sn := a.snap
	if !a.have {
		c.str(x, y, "Conectando...", stWarn)
		return
	}
	if sn.Online {
		name := sn.Name
		if name == "" {
			name = "Plex Media Server"
		}
		a.kv(c, x, y, "Servidor", trunc(name, in.w-12), stText)
		a.kv(c, x, y+1, "Estado", fmt.Sprintf("● En línea (%d ms)", sn.Latency.Milliseconds()), stOK)
	} else {
		a.kv(c, x, y, "Servidor", "-", stDim)
		a.kv(c, x, y+1, "Estado", "● Sin conexión", stBad)
		c.strMax(x, y+6, in.w-2, sn.Err, stBad, false)
	}
	if sn.Version != "" {
		c.strMax(x+10+2+len([]rune(sn.Name)), y, max(0, in.w-14-len([]rune(sn.Name))), "v"+sn.Version, stDim, false)
	}
	a.kv(c, x, y+2, "URL", trunc(a.cfg.URL, in.w-12), stDim)
	direct, trans := 0, 0
	for _, s := range sn.Sessions {
		if s.Mode == "Transcode" {
			trans++
		} else {
			direct++
		}
	}
	a.kv(c, x, y+3, "Streams", fmt.Sprintf("%d  (%d dir. / %d transc.)", len(sn.Sessions), direct, trans), stText)
	lan, wan := a.tr.Current()
	a.kv(c, x, y+4, "LAN", fmtRate(lan), stOK)
	a.kv(c, x, y+5, "WAN", fmtRate(wan), stWarn)
	if sn.Online {
		a.kv(c, x, y+6, "Pico", fmtRate(a.tr.Peak), stText)
	}
	if in.h > 7 {
		a.kv(c, x, y+7, "Total", fmt.Sprintf("%s en %s", fmtBytes(a.tr.TotalLan+a.tr.TotalWan), fmtDur(time.Since(a.started))), stText)
	}
}

func (a *App) drawSessions(c *canvas, w *Win) {
	cols := []col{
		{title: "Usuario", w: 10},
		{title: "Contenido"},
		{title: "Estado", w: 7, minW: 50},
		{title: "Modo", w: 10, minW: 62},
		{title: "Cliente", w: 14, minW: 78},
		{title: "Progreso", w: 14, minW: 92},
		{title: "IP", w: 15, minW: 110},
		{title: "Mb/s", w: 5, right: true},
	}
	var rows [][]cell
	for _, s := range a.snap.Sessions {
		stSt, stTxt := stOK, "Play"
		switch s.State {
		case "paused":
			stSt, stTxt = stWarn, "Pausa"
		case "buffering":
			stSt, stTxt = stBad, "Buffer"
		}
		md := stText
		if s.Mode == "Transcode" {
			md = stWarn
		}
		pct := s.Progress()
		bar := int(math.Round(pct * 8))
		prog := strings.Repeat("█", bar) + strings.Repeat("░", 8-bar) + fmt.Sprintf(" %3d%%", int(pct*100))
		rows = append(rows, []cell{
			txs(s.User, stLabel), tx(s.Title), txs(stTxt, stSt), txs(s.Mode, md),
			tx(s.Player), tx(prog), tx(s.Address), tx(fmt.Sprintf("%.1f", float64(s.Kbps)/1000)),
		})
	}
	msg := "No hay reproducciones activas"
	if !a.snap.Online && a.have {
		msg = "Servidor no disponible"
	}
	a.table(c, w, cols, rows, msg)
}

func (a *App) drawConns(c *canvas, w *Win) {
	cols := []col{
		{title: "Remoto", w: 22},
		{title: "Tipo", w: 4, minW: 40},
		{title: "Cliente"},
		{title: "Tiempo", w: 8, minW: 66},
		{title: "Salida", w: 10, right: true, minW: 50},
		{title: "Entrada", w: 10, right: true, minW: 80},
	}
	var rows [][]cell
	for _, cn := range a.conns {
		tp, ts := "WAN", stWarn
		if cn.LAN {
			tp, ts = "LAN", stOK
		}
		cl := a.byIP[cn.IP]
		if cl == "" {
			cl = "-"
		}
		dur := "-"
		if t, ok := a.first[cn.Key]; ok {
			dur = fmtDur(a.snap.At.Sub(t))
		}
		out, in := "n/d", "n/d"
		if cn.HasRates {
			out, in = fmtRate(cn.Tx), fmtRate(cn.Rx)
		}
		rows = append(rows, []cell{tx(cn.IP + ":" + cn.Port), txs(tp, ts), tx(cl), tx(dur), tx(out), tx(in)})
	}
	msg := "Sin conexiones al puerto de Plex"
	if a.snap.ConnsErr != "" {
		msg = a.snap.ConnsErr
	}
	a.table(c, w, cols, rows, msg)
}

// ---- Tablas ----

type col struct {
	title string
	w     int // 0 = flexible
	minW  int // ancho interior mínimo para mostrarla
	right bool
}
type cell struct {
	t   string
	st  tcell.Style
	has bool
}

func tx(t string) cell                  { return cell{t: t} }
func txs(t string, st tcell.Style) cell { return cell{t, st, true} }

func (a *App) table(c *canvas, w *Win, cols []col, rows [][]cell, empty string) {
	in := inner(w.r)
	var vis []col
	for _, cl := range cols {
		if in.w >= cl.minW {
			vis = append(vis, cl)
		}
	}
	fixed, flex := 0, 0
	for _, cl := range vis {
		if cl.w > 0 {
			fixed += cl.w
		} else {
			flex++
		}
	}
	rem := in.w - 2 - fixed - (len(vis) - 1)
	flexW := 6
	if flex > 0 && rem/flex > flexW {
		flexW = rem / flex
	}
	widths := make([]int, len(vis))
	for i, cl := range vis {
		widths[i] = cl.w
		if cl.w == 0 {
			widths[i] = flexW
		}
	}
	x0 := in.x + 1
	x := x0
	for i, cl := range vis {
		c.strMax(x, in.y, widths[i], cl.title, stHdr, cl.right)
		x += widths[i] + 1
	}
	visible := in.h - 1
	if visible < 1 {
		return
	}
	if len(rows) == 0 {
		c.strMax(in.x+1, in.y+2, in.w-2, empty, stDim, false)
		return
	}
	w.sel = max(0, min(len(rows)-1, w.sel))
	if w.sel < w.top {
		w.top = w.sel
	}
	if w.sel >= w.top+visible {
		w.top = w.sel - visible + 1
	}
	w.top = max(0, min(max(0, len(rows)-visible), w.top))
	for i := 0; i < visible && w.top+i < len(rows); i++ {
		ri := w.top + i
		y := in.y + 1 + i
		selected := ri == w.sel && a.focus == w.id
		if selected {
			c.fill(rect{in.x, y, in.w, 1}, ' ', stSel)
		}
		x = x0
		for j, cl := range vis {
			cellv := rows[ri][indexOf(cols, cl.title)]
			st := stText
			if cellv.has {
				st = cellv.st
			}
			if selected {
				st = stSel
			}
			c.strMax(x, y, widths[j], cellv.t, st, cl.right)
			x += widths[j] + 1
		}
	}
	if len(rows) > visible {
		bx := w.r.x + w.r.w - 1
		th := max(1, in.h-2)
		for y := 0; y < in.h; y++ {
			c.put(bx, in.y+y, '▒', stFrame)
		}
		pos := 0
		if len(rows) > visible {
			pos = w.top * (in.h - 1) / (len(rows) - visible)
		}
		_ = th
		c.put(bx, in.y+min(pos, in.h-1), '■', stFrameAct)
	}
}

func indexOf(cols []col, title string) int {
	for i, c := range cols {
		if c.title == title {
			return i
		}
	}
	return 0
}

// ---- Gráfica ----

var eighths = []rune{' ', '▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

func niceMax(v float64) float64 {
	if v < 1 {
		return 1
	}
	p := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range []float64{1, 2, 5, 10} {
		if v <= m*p {
			return m * p
		}
	}
	return 10 * p
}

func (a *App) drawGraph(c *canvas, w *Win) {
	in := inner(w.r)
	win := windows[a.winIdx] * 60
	lanNow, wanNow := a.tr.Current()
	// Leyenda
	x := in.x + 1
	x = c.str(x, in.y, "■", sty(cLGreen, cBlue))
	x = c.str(x, in.y, " LAN  ", stText)
	x = c.str(x, in.y, "■", sty(cYellow, cBlue))
	x = c.str(x, in.y, " WAN   ", stText)
	src := "stats Plex"
	if !a.tr.HaveStats {
		src = "estimado por sesiones"
	}
	c.strMax(x, in.y, in.x+in.w-x-1, fmt.Sprintf("Ahora %s | Pico %s | ventana %s | %s | 1-7 +/-",
		fmtRate(lanNow+wanNow), fmtRate(a.tr.Peak), fmtWindow(windows[a.winIdx]), src), stDim, false)

	axisW := 10
	px := in.x + axisW
	pw := in.w - axisW - 1
	ph := in.h - 2
	if pw < 8 || ph < 2 {
		return
	}
	py := in.y + 1
	lan, wan := a.tr.Series(pw, win)
	peak := 0.0
	for i := range lan {
		peak = math.Max(peak, (lan[i]+wan[i])*8/1e6)
	}
	top := niceMax(peak * 1.05)
	// Ejes
	for r := 0; r < ph; r++ {
		if r == 0 || r == ph-1 || r == ph/2 {
			v := top * float64(ph-r-boolInt(r == ph-1)) / float64(ph)
			if r == ph-1 {
				v = 0
			}
			if r == 0 {
				v = top
			}
			if r == ph/2 {
				v = top / 2
			}
			c.strMax(in.x, py+r, axisW-2, fmt.Sprintf("%.4g M", v), stLabel, true)
			c.put(px-1, py+r, '┤', stFrame)
		} else {
			c.put(px-1, py+r, '│', stFrame)
		}
	}
	for i := 0; i < pw; i++ {
		lE := int(math.Round(lan[i] * 8 / 1e6 / top * float64(ph*8)))
		tE := int(math.Round((lan[i] + wan[i]) * 8 / 1e6 / top * float64(ph*8)))
		for r := 0; r < ph; r++ { // r=0 es la fila inferior
			y := py + ph - 1 - r
			l := clamp(lE-r*8, 0, 8)
			t := clamp(tE-r*8, 0, 8)
			switch {
			case t == 0:
				if r == ph/2 {
					c.put(px+i, y, '·', stGrid)
				}
			case l == t:
				c.put(px+i, y, eighths[l], sty(cLGreen, cBlue))
			case l == 0:
				c.put(px+i, y, eighths[t], sty(cYellow, cBlue))
			default:
				c.put(px+i, y, eighths[l], sty(cLGreen, cYellow))
			}
		}
	}
	// Eje de tiempo
	ty := py + ph
	c.str(px-1, ty, "└", stFrame)
	for i := 0; i < pw; i++ {
		c.put(px+i, ty, '─', stFrame)
	}
	total := time.Duration(win) * time.Second
	c.str(px, ty, "-"+fmtSpan(total), stDim)
	c.strMax(px+pw-5, ty, 5, "ahora", stDim, true)
	mid := "-" + fmtSpan(total/2)
	c.str(px+pw/2-len(mid)/2, ty, mid, stDim)
}

// ---- Barra de menús, estado, desplegables, diálogo ----

func (a *App) drawMenuBar(c *canvas) {
	c.fill(rect{0, 0, a.W, 1}, ' ', stMenu)
	a.menuX = a.menuX[:0]
	x := 1
	for i, m := range a.menus {
		w := hotLen(m.title) + 2
		a.menuX = append(a.menuX, x)
		if a.menuOpen && i == a.menuIdx {
			c.fill(rect{x, 0, w, 1}, ' ', stMenuSel)
			c.hot(x+1, 0, m.title, stMenuSel, stMenuSelH)
		} else {
			c.hot(x+1, 0, m.title, stMenu, stMenuHot)
		}
		x += w
	}
	title := "Plex Monitor"
	if a.paused {
		title += " [PAUSA]"
	}
	c.str(a.W-9, 0, time.Now().Format("15:04:05"), stMenu)
	c.str(a.W-12-len([]rune(title)), 0, title, stMenu)
}

func (a *App) drawStatus(c *canvas) {
	y := a.H - 1
	c.fill(rect{0, y, a.W, 1}, ' ', stMenu)
	a.status = a.status[:0]
	items := []struct {
		l string
		f func()
	}{
		{"~F1~ Ayuda", func() { a.openDlg(dlgAbout) }},
		{"~F2~ Pausa", a.togglePause},
		{"~F3~ Refrescar", a.refresh},
		{"~F5~ Ampliar", func() { a.zoom = !a.zoom }},
		{"~F6~ Ventana", func() { a.nextWin(1) }},
		{"~F10~ Menú", func() { a.menuOpen, a.menuIdx, a.itemIdx = true, 0, 0 }},
		{"~Alt-X~ Salir", func() { a.quit = true }},
	}
	x := 1
	for _, it := range items {
		w := hotLen(it.l)
		c.hot(x, y, it.l, stMenu, stMenuHot)
		a.status = append(a.status, hit{rect{x, y, w, 1}, it.f})
		x += w + 2
	}
	ind, st := "● sin datos", sty(cDGray, cLGray)
	switch {
	case a.have && a.snap.Online:
		ind, st = "● conectado", sty(cGreen, cLGray)
	case a.have:
		ind, st = "● desconectado", sty(cRed, cLGray)
	}
	if x+len([]rune(ind))+2 < a.W {
		c.str(a.W-len([]rune(ind))-1, y, ind, st)
	}
}

func (a *App) drawDropdown(c *canvas) {
	m := a.menus[a.menuIdx]
	w := 0
	for _, it := range m.items {
		w = max(w, hotLen(it.label)+len(it.key)+3)
	}
	w += 4
	r := rect{a.menuX[a.menuIdx], 1, w, len(m.items) + 2}
	if r.x+r.w > a.W {
		r.x = a.W - r.w
	}
	a.dropR = r
	c.fill(r, ' ', stMenu)
	c.frame(r, stMenu, false)
	for i, it := range m.items {
		y := r.y + 1 + i
		if it.sep {
			c.put(r.x, y, '├', stMenu)
			c.put(r.x+r.w-1, y, '┤', stMenu)
			for x := r.x + 1; x < r.x+r.w-1; x++ {
				c.put(x, y, '─', stMenu)
			}
			continue
		}
		st, hs := stMenu, stMenuHot
		if i == a.itemIdx {
			st, hs = stMenuSel, stMenuSelH
			c.fill(rect{r.x + 1, y, r.w - 2, 1}, ' ', stMenuSel)
		}
		c.hot(r.x+2, y, it.label, st, hs)
		c.str(r.x+r.w-2-len(it.key), y, it.key, st)
	}
	c.shadow(r)
}

// ---- Entrada ----

func (a *App) selMove(d int) {
	w := a.wins[a.focus]
	w.sel += d
}

func (a *App) rowsOf(id winID) int {
	switch id {
	case wSessions:
		return len(a.snap.Sessions)
	case wConns:
		return len(a.conns)
	}
	return 0
}

func (a *App) handle(ev tcell.Event) {
	switch e := ev.(type) {
	case *tcell.EventResize:
		a.s.Sync()
	case *tcell.EventKey:
		a.onKey(e)
	case *tcell.EventMouse:
		a.onMouse(e)
	}
}

func (a *App) openMenu(i int) { a.menuOpen, a.menuIdx, a.itemIdx = true, i, 0; a.skipSep(1) }

func (a *App) skipSep(d int) {
	items := a.menus[a.menuIdx].items
	for i := 0; i < len(items) && items[a.itemIdx].sep; i++ {
		a.itemIdx = (a.itemIdx + d + len(items)) % len(items)
	}
}

func (a *App) runItem() {
	it := a.menus[a.menuIdx].items[a.itemIdx]
	a.menuOpen = false
	if it.act != nil {
		it.act()
	}
}

func (a *App) onKey(e *tcell.EventKey) {
	if a.dlg {
		a.dlgKey(e)
		return
	}
	if a.menuOpen {
		n := len(a.menus[a.menuIdx].items)
		switch e.Key() {
		case tcell.KeyEsc, tcell.KeyF10:
			a.menuOpen = false
		case tcell.KeyLeft:
			a.openMenu((a.menuIdx + len(a.menus) - 1) % len(a.menus))
		case tcell.KeyRight:
			a.openMenu((a.menuIdx + 1) % len(a.menus))
		case tcell.KeyUp:
			a.itemIdx = (a.itemIdx + n - 1) % n
			a.skipSep(-1)
		case tcell.KeyDown:
			a.itemIdx = (a.itemIdx + 1) % n
			a.skipSep(1)
		case tcell.KeyEnter:
			a.runItem()
		case tcell.KeyRune:
			for i, it := range a.menus[a.menuIdx].items {
				if !it.sep && hotKey(it.label) == lower(e.Rune()) {
					a.itemIdx = i
					a.runItem()
					break
				}
			}
		}
		return
	}
	alt := e.Modifiers()&tcell.ModAlt != 0
	switch e.Key() {
	case tcell.KeyCtrlC:
		a.quit = true
	case tcell.KeyF1:
		a.openDlg(dlgAbout)
	case tcell.KeyF2:
		a.togglePause()
	case tcell.KeyF3:
		a.refresh()
	case tcell.KeyF5:
		a.zoom = !a.zoom
	case tcell.KeyF6, tcell.KeyTab:
		a.nextWin(1)
	case tcell.KeyBacktab:
		a.nextWin(-1)
	case tcell.KeyF8:
		a.nextTheme()
	case tcell.KeyF10:
		a.openMenu(0)
	case tcell.KeyUp:
		a.selMove(-1)
	case tcell.KeyDown:
		a.selMove(1)
	case tcell.KeyPgUp:
		a.selMove(-5)
	case tcell.KeyPgDn:
		a.selMove(5)
	case tcell.KeyHome:
		a.selMove(-1 << 20)
	case tcell.KeyEnd:
		a.selMove(a.rowsOf(a.focus))
	case tcell.KeyRune:
		r := lower(e.Rune())
		if alt {
			if r == 'x' {
				a.quit = true
				return
			}
			for i, m := range a.menus {
				if hotKey(m.title) == r {
					a.openMenu(i)
					return
				}
			}
			return
		}
		switch r {
		case 'q':
			a.quit = true
		case '+', '=':
			a.setScale(1)
		case '-', '_':
			a.setScale(-1)
		case '1', '2', '3', '4', '5', '6', '7':
			a.setWindow(int(r - '1'))
		case 'p':
			a.togglePause()
		case 'z':
			a.zoom = !a.zoom
		}
	}
}

func (a *App) onMouse(e *tcell.EventMouse) {
	x, y := e.Position()
	btn := e.Buttons()
	press := btn&tcell.Button1 != 0 && a.prevBtn&tcell.Button1 == 0
	a.prevBtn = btn
	if a.dlg && a.dlgKind == dlgLicense {
		if btn&tcell.WheelUp != 0 {
			a.licTop = max(0, a.licTop-3)
		}
		if btn&tcell.WheelDown != 0 {
			a.licTop += 3
		}
	}
	if btn&tcell.WheelUp != 0 && !a.dlg && !a.menuOpen {
		a.selMove(-1)
		return
	}
	if btn&tcell.WheelDown != 0 && !a.dlg && !a.menuOpen {
		a.selMove(1)
		return
	}
	if !press {
		return
	}
	if a.dlg {
		for _, h := range append([]hit{}, a.dlgBtns...) {
			if h.r.contains(x, y) {
				h.act()
				break
			}
		}
		return
	}
	if a.menuOpen {
		if a.dropR.contains(x, y) {
			i := y - a.dropR.y - 1
			items := a.menus[a.menuIdx].items
			if i >= 0 && i < len(items) && !items[i].sep {
				a.itemIdx = i
				a.runItem()
			}
			return
		}
		a.menuOpen = false
		if y != 0 {
			return
		}
	}
	if y == 0 {
		for i, m := range a.menus {
			if x >= a.menuX[i] && x < a.menuX[i]+hotLen(m.title)+2 {
				a.openMenu(i)
				return
			}
		}
		return
	}
	if y == a.H-1 {
		for _, h := range a.status {
			if h.r.contains(x, y) {
				h.act()
				return
			}
		}
		return
	}
	order := []winID{a.focus}
	for i := nWins - 1; i >= 0; i-- {
		if i != a.focus {
			order = append(order, i)
		}
	}
	for _, id := range order {
		w := a.wins[id]
		if a.zoom && id != a.focus {
			continue
		}
		if !w.r.contains(x, y) {
			continue
		}
		a.focus = id
		if y == w.r.y && x >= w.r.x+w.r.w-5 && x < w.r.x+w.r.w-2 {
			a.zoom = !a.zoom
			return
		}
		in := inner(w.r)
		if in.contains(x, y) && y > in.y {
			w.sel = w.top + (y - in.y - 1)
		}
		return
	}
}

// ---- Utilidades ----

func lower(r rune) rune { return []rune(strings.ToLower(string(r)))[0] }

func clamp(v, lo, hi int) int { return max(lo, min(hi, v)) }

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func trunc(s string, n int) string {
	rs := []rune(s)
	if n <= 0 {
		return ""
	}
	if len(rs) > n {
		return string(rs[:n-1]) + "…"
	}
	return s
}

func fmtRate(bytesPerSec float64) string {
	b := bytesPerSec * 8
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.2f Gb/s", b/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%.1f Mb/s", b/1e6)
	case b >= 1e3:
		return fmt.Sprintf("%.0f kb/s", b/1e3)
	}
	return fmt.Sprintf("%.0f b/s", b)
}

func fmtBytes(b float64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.2f GB", b/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", b/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.0f KB", b/(1<<10))
	}
	return fmt.Sprintf("%.0f B", b)
}

func fmtDur(d time.Duration) string {
	s := int(d.Seconds())
	if s < 0 {
		s = 0
	}
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s%3600/60, s%60)
}

func fmtSpan(d time.Duration) string {
	s := int(d.Seconds())
	if s >= 120 {
		return fmt.Sprintf("%dm", s/60)
	}
	return fmt.Sprintf("%ds", s)
}

// ---- Bucle principal ----

func runPoller(src Source, every time.Duration, out chan<- Snapshot, poke <-chan struct{}, stop <-chan struct{}) {
	t := time.NewTicker(every)
	defer t.Stop()
	do := func() {
		select {
		case out <- src.Poll():
		case <-stop:
		}
	}
	do()
	for {
		select {
		case <-t.C:
			do()
		case <-poke:
			do()
		case <-stop:
			return
		}
	}
}

func (a *App) run(src Source) {
	evCh := make(chan tcell.Event, 16)
	go func() {
		for {
			ev := a.s.PollEvent()
			if ev == nil {
				close(evCh)
				return
			}
			evCh <- ev
		}
	}()
	snapCh := make(chan Snapshot, 1)
	stop := make(chan struct{})
	defer close(stop)
	go runPoller(src, a.cfg.Interval, snapCh, a.poke, stop)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	a.layout()
	a.draw()
	for !a.quit {
		select {
		case ev, ok := <-evCh:
			if !ok {
				return
			}
			a.handle(ev)
		case sn := <-snapCh:
			a.apply(sn)
		case <-tick.C:
		}
		a.layout()
		a.draw()
	}
}
