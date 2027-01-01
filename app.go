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
var windows = []int{1, 5, 15, 30, 60, 120, 180, 360, 720, 1440, 10080, 43200}

// memWindow: hasta aquí (segundos) la gráfica usa la memoria (1 s de resolución); más allá, el historial en disco.
const memWindow = 180 * 60

var svcOrder = []string{"plex", "navidrome"}
var svcLabel = map[string]string{"plex": "Plex", "navidrome": "Navidrome"}

type App struct {
	s          tcell.Screen
	cfg        Config
	W, H       int
	wins       [nWins]*Win
	focus      winID
	zoom       bool
	winIdx     int
	trs        map[string]*Traffic
	snaps      map[string]Snapshot
	have       bool
	peak       float64
	view       string // all | plex | navidrome
	navi       bool
	hist       *History
	sessions   []Session
	pollers    map[string]*poller
	snapCh     chan Snapshot
	form       *naviForm
	flash      string
	dmn        *daemonDlg
	upd        *updateDlg
	reexec     bool // al salir, volver a ejecutar el binario (tras una actualización)
	sys        SysStats
	sysHist    []SysStats // últimas lecturas (unos 10 min) para la mini-gráfica
	sysHave    bool
	dmnSt      DaemonStatus
	dmnHave    bool
	dmnBusy    bool
	dmnAt      time.Time
	flashUntil time.Time
	paused     bool
	started    time.Time
	first      map[string]time.Time
	conns      []ConnInfo
	byIP       map[string]string
	menus      []menuDef
	menuOpen   bool
	menuIdx    int
	itemIdx    int
	menuX      []int
	dropR      rect
	dlg        bool
	dlgKind    int
	dlgBtns    []hit
	licTop     int
	licW       int
	licLines   []string
	quit       bool
	prevBtn    tcell.ButtonMask
	status     []hit
	user       userCfg
	theme      string
	warns      []string
}

func newApp(s tcell.Screen, cfg Config) *App {
	a := &App{s: s, cfg: cfg, started: time.Now(),
		trs: map[string]*Traffic{"plex": NewTraffic(), "navidrome": NewTraffic()}, snaps: map[string]Snapshot{},
		pollers: map[string]*poller{}, first: map[string]time.Time{}, byIP: map[string]string{}, focus: wSessions, view: "all",
		navi: cfg.NaviURL != "" || cfg.Demo, hist: NewHistory(dataDirFor(cfg.DataDir, false))}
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
		{"~C~onfiguración", []menuItem{
			{label: "~N~avidrome...", key: "F9", act: a.openNaviForm},
			{label: "~T~elegram...", key: "F7", act: a.openTelegramForm},
			{sep: true},
			{label: "~D~aemon...", key: "F4", act: a.openDaemonDlg},
		}},
		{"~V~entana", []menuItem{
			{label: "~S~iguiente", key: "F6", act: func() { a.nextWin(1) }},
			{label: "~A~nterior", key: "S-Tab", act: func() { a.nextWin(-1) }},
			{label: "A~m~pliar / restaurar", key: "F5", act: func() { a.zoom = !a.zoom }},
			{sep: true},
			{label: "~R~ecursos del servidor...", key: "Ctrl-R", act: a.openSysDlg},
		}},
		{"~G~ráfica", []menuItem{}},
		{"~T~ema", nil},
		{"A~y~uda", []menuItem{
			{label: "~T~eclas", act: func() { a.openDlg(dlgKeys) }},
			{label: "~L~icencia", act: func() { a.openDlg(dlgLicense) }},
			{label: "Buscar ac~t~ualizaciones...", key: "Ctrl-U", act: a.openUpdateDlg},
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
	for _, p := range a.pollers {
		select {
		case p.poke <- struct{}{}:
		default:
		}
	}
}

// poller: un sondeo en marcha que se puede parar (al reconfigurar el servicio).
type poller struct{ stop, poke chan struct{} }

func svcOf(src Source) string {
	switch src.(type) {
	case *NavidromeSource, *DemoNavidrome:
		return "navidrome"
	}
	return "plex"
}

func (a *App) startPoller(src Source) {
	if a.snapCh == nil {
		return
	}
	svc := svcOf(src)
	a.stopPoller(svc)
	p := &poller{stop: make(chan struct{}), poke: make(chan struct{}, 1)}
	a.pollers[svc] = p
	go runPoller(src, a.cfg.Interval, a.snapCh, p.poke, p.stop)
}

func (a *App) stopPoller(svc string) {
	if p, ok := a.pollers[svc]; ok {
		close(p.stop)
		delete(a.pollers, svc)
	}
}

// applyNavidrome aplica en caliente una nueva configuración de Navidrome.
func (a *App) applyNavidrome(url, user, pass string) {
	a.cfg.NaviURL, a.cfg.NaviUser, a.cfg.NaviPass = url, user, pass
	a.stopPoller("navidrome")
	a.navi = url != "" || a.cfg.Demo
	if url == "" && !a.cfg.Demo {
		delete(a.snaps, "navidrome")
		a.trs["navidrome"] = NewTraffic()
		a.view = "all"
	} else if a.snapCh != nil {
		a.startPoller(NewNavidromeSource(url, user, pass))
	}
	a.rebuildGraphMenu()
	a.rebuild()
}

// naviIssue describe un problema de configuración de Navidrome ("" si no hay ninguno).
func (a *App) naviIssue() string {
	switch {
	case a.cfg.Demo:
		return ""
	case a.cfg.NaviURL == "":
		return "no"
	case a.cfg.NaviUser == "" || a.cfg.NaviPass == "":
		return "creds"
	}
	return ""
}

// startupChecks avisa al arrancar si Navidrome no está (bien) configurado.
func (a *App) startupChecks() {
	if iss := a.naviIssue(); iss != "" && !a.user.NaviWarnOff {
		a.openDlg(dlgNaviWarn)
	}
}
func (a *App) nextWin(d int) { a.focus = winID((int(a.focus) + d + int(nWins)) % int(nWins)) }
func fmtWindow(m int) string {
	switch {
	case m >= 1440 && m%1440 == 0:
		return fmt.Sprintf("%d d", m/1440)
	case m >= 60 && m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d min", m)
}

// winKey: tecla rápida de cada ventana de tiempo (1-9, 0, d, m).
func winKey(i int) string {
	return []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "0", "d", "m"}[i]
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
			label: fmt.Sprintf("~%s~ %s%s", winKey(i), mark, fmtWindow(m)),
			act:   func() { a.setWindow(i) },
		})
	}
	items = append(items, menuItem{sep: true},
		menuItem{label: "~+~ Más tiempo", key: "+", act: func() { a.setScale(1) }},
		menuItem{label: "~-~ Menos tiempo", key: "-", act: func() { a.setScale(-1) }})
	if a.navi {
		items = append(items, menuItem{sep: true})
		for _, v := range []struct{ id, k, l string }{{"all", "t", "Todos los servicios"}, {"plex", "p", "Solo Plex"}, {"navidrome", "n", "Solo Navidrome"}} {
			v := v
			mark := "  "
			if a.view == v.id {
				mark = "• "
			}
			items = append(items, menuItem{label: fmt.Sprintf("~%s~ %s%s", v.k, mark, v.l), act: func() { a.setView(v.id) }})
		}
	}
	for i := range a.menus {
		if hotKey(a.menus[i].title) == 'g' {
			a.menus[i].items = items
		}
	}
}

func (a *App) setView(v string) {
	if !a.navi {
		return
	}
	a.view = v
	a.rebuildGraphMenu()
}

func (a *App) nextView() {
	order := []string{"all", "plex", "navidrome"}
	for i, v := range order {
		if v == a.view {
			a.setView(order[(i+1)%len(order)])
			return
		}
	}
}

// svcs devuelve los servicios que muestra la gráfica según el filtro.
func (a *App) svcs() []string {
	switch {
	case !a.navi:
		return []string{"plex"}
	case a.view == "plex" || a.view == "navidrome":
		return []string{a.view}
	}
	return svcOrder
}

func (a *App) anchor() int64 {
	var end int64
	for _, sv := range a.svcs() {
		end = max(end, a.trs[sv].latest)
	}
	return end
}

// series devuelve las columnas de la gráfica: memoria (1 s) o historial en disco para ventanas largas.
func (a *App) series(n, window int) (lan, wan []float64) {
	end := a.anchor()
	if window <= memWindow {
		lan, wan = make([]float64, n), make([]float64, n)
		for _, sv := range a.svcs() {
			l, w := a.trs[sv].Series(n, window, end)
			for i := range lan {
				lan[i] += l[i]
				wan[i] += w[i]
			}
		}
		return
	}
	a.hist.Refresh(window/86400 + 1)
	if end == 0 {
		end = time.Now().Unix()
	}
	return a.hist.Series(a.svcs(), n, window, end, a.trs)
}

func (a *App) current() (lan, wan float64) {
	for _, sv := range a.svcs() {
		l, w := a.trs[sv].Current()
		lan += l
		wan += w
	}
	return
}

// ---- Datos ----

func (a *App) apply(sn Snapshot) {
	if a.paused {
		return
	}
	if sn.Svc == "" {
		sn.Svc = "plex"
	}
	if sn.Svc == "navidrome" && !a.navi {
		return // snapshot rezagado de un sondeo ya parado
	}
	a.snaps[sn.Svc], a.have = sn, true
	tr := a.trs[sn.Svc]
	if tr == nil {
		tr = NewTraffic()
		a.trs[sn.Svc] = tr
	}
	tr.ingest(sn)
	a.rebuild()
}

// rebuild recompone sesiones, conexiones y pico a partir de las últimas instantáneas.
func (a *App) rebuild() {
	a.sessions = a.sessions[:0]
	a.byIP = map[string]string{}
	seen := map[string]bool{}
	conns := []ConnInfo{}
	var cur float64
	for _, sv := range svcOrder {
		s, ok := a.snaps[sv]
		if !ok {
			continue
		}
		a.sessions = append(a.sessions, s.Sessions...)
		for _, x := range s.Sessions {
			if x.Address != "" {
				a.byIP[sv+"|"+x.Address] = x.User + "/" + x.Player
			}
		}
		for _, c := range s.Conns {
			seen[c.Key] = true
			if _, ok := a.first[c.Key]; !ok {
				a.first[c.Key] = s.At
			}
		}
		conns = append(conns, s.Conns...)
		l, w := a.trs[sv].Current()
		cur += l + w
	}
	a.conns = conns
	a.peak = max(a.peak, cur)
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
	if dh >= 30 {
		topH = 11 // cabe también la línea del daemon
	}
	if dh >= 34 {
		topH = 12 // y el historial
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
	if a.dlg && a.dlgKind == dlgNaviForm && a.form != nil && a.form.focus < 3 {
		a.s.ShowCursor(a.form.cx, a.form.cy)
	} else {
		a.s.HideCursor()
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

func (a *App) svcLine(c *canvas, x, y, w int, sv string) {
	sn, ok := a.snaps[sv]
	label := svcLabel[sv]
	if !ok {
		a.kv(c, x, y, label, "● conectando...", stWarn)
		return
	}
	if sn.Online {
		txt := fmt.Sprintf("● %d ms", sn.Latency.Milliseconds())
		if sn.Version != "" {
			txt += " v" + sn.Version
		}
		a.kv(c, x, y, label, trunc(txt, w-11), stOK)
		return
	}
	a.kv(c, x, y, label, trunc("● "+firstNonEmpty(sn.Err, "sin conexión"), w-11), stBad)
}

func (a *App) drawServer(c *canvas, w *Win) {
	in := inner(w.r)
	x, y := in.x+1, in.y
	a.svcLine(c, x, y, in.w-2, "plex")
	if a.navi {
		a.svcLine(c, x, y+1, in.w-2, "navidrome")
	} else {
		a.kv(c, x, y+1, "Navidrome", "○ sin configurar (F9)", stWarn)
	}
	var parts []string
	for _, sv := range svcOrder {
		if sv == "navidrome" && !a.navi {
			continue
		}
		sn := a.snaps[sv]
		trans := 0
		for _, s := range sn.Sessions {
			if s.Mode == "Transcode" {
				trans++
			}
		}
		p := fmt.Sprintf("%s %d", string([]rune(svcLabel[sv])[0]), len(sn.Sessions))
		if trans > 0 {
			p += fmt.Sprintf(" (%d tc)", trans)
		}
		parts = append(parts, p)
	}
	a.kv(c, x, y+2, "Streams", strings.Join(parts, "   "), stText)
	lan, wan := a.current()
	a.kv(c, x, y+3, "LAN", fmtRate(lan), stOK)
	a.kv(c, x, y+4, "WAN", fmtRate(wan), stWarn)
	a.kv(c, x, y+5, "Pico", fmtRate(a.peak), stText)
	var tot float64
	for _, sv := range a.svcs() {
		tot += a.trs[sv].TotalLan + a.trs[sv].TotalWan
	}
	a.kv(c, x, y+6, "Total", fmt.Sprintf("%s en %s", fmtBytes(tot), fmtDur(time.Since(a.started))), stText)
	if in.h > 7 {
		txt, st := a.sysSummary()
		a.kv(c, x, y+7, "Sistema", trunc(txt, in.w-12), st)
	}
	if in.h > 8 {
		txt, st := a.daemonSummary()
		a.kv(c, x, y+8, "Daemon", trunc(txt, in.w-12), st)
	}
	if in.h > 9 {
		a.hist.Refresh(1)
		hs := "sin datos (daemon)"
		if n := a.hist.Minutes(); n > 0 {
			hs = fmt.Sprintf("%s guardados", fmtSpan(time.Duration(n)*time.Minute))
		}
		a.kv(c, x, y+9, "Historial", trunc(hs, in.w-12), stDim)
	}
}

func (a *App) drawSessions(c *canvas, w *Win) {
	cols := []col{
		{title: "Usuario", w: 10},
		{title: "Contenido"},
		{title: "Srv", w: 4, minW: 48},
		{title: "Estado", w: 7, minW: 50},
		{title: "Modo", w: 10, minW: 62},
		{title: "Cliente", w: 14, minW: 78},
		{title: "Progreso", w: 14, minW: 92},
		{title: "IP", w: 15, minW: 110},
		{title: "Mb/s", w: 5, right: true},
	}
	var rows [][]cell
	for _, s := range a.sessions {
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
		prog, usr, srv := "", stLabel, "Plex"
		if s.Svc == "navidrome" {
			usr, srv = stOK, "Navi"
		} else {
			pct := s.Progress()
			bar := int(math.Round(pct * 8))
			prog = strings.Repeat("█", bar) + strings.Repeat("░", 8-bar) + fmt.Sprintf(" %3d%%", int(pct*100))
		}
		rows = append(rows, []cell{
			txs(s.User, usr), tx(s.Title), txs(srv, usr), txs(stTxt, stSt), txs(s.Mode, md),
			tx(s.Player), tx(prog), tx(firstNonEmpty(s.Address, "-")), tx(fmt.Sprintf("%.1f", float64(s.Kbps)/1000)),
		})
	}
	msg := "No hay reproducciones activas"
	if a.have && !a.anyOnline() {
		msg = "Servidores no disponibles"
	}
	a.table(c, w, cols, rows, msg)
}

func (a *App) allOnline() bool {
	for _, sv := range svcOrder {
		if sv == "navidrome" && !a.navi {
			continue
		}
		if sn, ok := a.snaps[sv]; !ok || !sn.Online {
			return false
		}
	}
	return true
}

func (a *App) anyOnline() bool {
	for _, sn := range a.snaps {
		if sn.Online {
			return true
		}
	}
	return false
}

func (a *App) drawConns(c *canvas, w *Win) {
	cols := []col{
		{title: "Remoto", w: 22},
		{title: "Srv", w: 4, minW: 44},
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
		cl := a.byIP[cn.Svc+"|"+cn.IP]
		srv := "Plex"
		if cn.Svc == "navidrome" {
			srv = "Navi"
		}
		if cl == "" {
			cl = "-"
		}
		dur := "-"
		if t, ok := a.first[cn.Key]; ok {
			dur = fmtDur(time.Since(t))
		}
		out, in := "n/d", "n/d"
		if cn.HasRates {
			out, in = fmtRate(cn.Tx), fmtRate(cn.Rx)
		}
		rows = append(rows, []cell{tx(cn.IP + ":" + cn.Port), tx(srv), txs(tp, ts), tx(cl), tx(dur), tx(out), tx(in)})
	}
	msg := "Sin conexiones a los puertos de Plex/Navidrome"
	for _, sn := range a.snaps {
		if sn.ConnsErr != "" {
			msg = sn.ConnsErr
		}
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
	lanNow, wanNow := a.current()
	axisW := 10
	px := in.x + axisW
	pw := in.w - axisW - 1
	ph := in.h - 2
	if pw < 8 || ph < 2 {
		return
	}
	py := in.y + 1
	lan, wan := a.series(pw, win)
	peak := 0.0
	for i := range lan {
		peak = math.Max(peak, (lan[i]+wan[i])*8/1e6)
	}
	top := niceMax(peak * 1.05)
	// Leyenda
	x := in.x + 1
	x = c.str(x, in.y, "■", sty(cLGreen, cBlue))
	x = c.str(x, in.y, " LAN  ", stText)
	x = c.str(x, in.y, "■", sty(cYellow, cBlue))
	x = c.str(x, in.y, " WAN   ", stText)
	who := "Plex"
	if a.navi {
		who = map[string]string{"all": "Todo", "plex": "Plex", "navidrome": "Navidrome"}[a.view]
	}
	var srcs []string
	for _, sv := range a.svcs() {
		if b := a.snaps[sv].BWSrc; b != "" {
			srcs = append(srcs, string([]rune(svcLabel[sv])[0])+":"+b)
		}
	}
	info := fmt.Sprintf("%s · ahora %s · pico %s · %s", who, fmtRate(lanNow+wanNow), fmtRate(peak*1e6/8), fmtWindow(windows[a.winIdx]))
	if win > memWindow {
		if a.hist.Minutes() == 0 {
			info += " · sin historial (daemon)"
		} else {
			info += " · historial"
		}
	} else if len(srcs) > 0 {
		info += " · " + strings.Join(srcs, " ")
	}
	c.strMax(x, in.y, in.x+in.w-x-1, info, stDim, false)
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
				c.put(px+i, y, eighths[l], styRaw(cLGreen, cBlue))
			case l == 0:
				c.put(px+i, y, eighths[t], styRaw(cYellow, cBlue))
			default:
				c.put(px+i, y, eighths[l], styRaw(cLGreen, cYellow))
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
	if a.flash != "" && time.Now().Before(a.flashUntil) {
		c.fill(rect{0, y, a.W, 1}, ' ', stMenu) // el mensaje ocupa toda la barra
		a.status = a.status[:0]
		c.strMax(1, y, a.W-2, a.flash, sty(cBlack, cLGray).Bold(true), false)
		return
	}
	ind, st := "● sin datos", sty(cDGray, cLGray)
	switch {
	case a.have && a.allOnline():
		ind, st = "● conectado", sty(cGreen, cLGray)
	case a.have && a.anyOnline():
		ind, st = "● parcial", sty(cBlack, cLGray)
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
		return len(a.sessions)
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
	case *daemonEvent:
		a.onDaemonEvent(e)
	case *updateEvent:
		a.onUpdateEvent(e)
	case *sysEvent:
		a.onSysEvent(e)
	case *naviTestEvent:
		if a.form != nil {
			a.form.busy, a.form.ok, a.form.msg = false, e.ok, e.msg
		}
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
	case tcell.KeyCtrlR:
		a.openSysDlg()
	case tcell.KeyCtrlU:
		a.openUpdateDlg()
	case tcell.KeyF4:
		a.openDaemonDlg()
	case tcell.KeyF7:
		a.openTelegramForm()
	case tcell.KeyF8:
		a.nextTheme()
	case tcell.KeyF9:
		a.openNaviForm()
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
		case 's':
			a.nextView()
		case '1', '2', '3', '4', '5', '6', '7', '8', '9':
			a.setWindow(int(r - '1'))
		case '0':
			a.setWindow(9)
		case 'd':
			a.setWindow(10)
		case 'm':
			a.setWindow(11)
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
		if a.dlgKind == dlgNaviForm && a.form != nil {
			for i, r := range a.form.rects {
				if r.contains(x, y) {
					a.form.focus = i
					return
				}
			}
		}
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
	sec := int(d.Seconds())
	switch {
	case sec >= 2*86400:
		return fmt.Sprintf("%dd", sec/86400)
	case sec >= 7200:
		return fmt.Sprintf("%dh", sec/3600)
	case sec >= 120:
		return fmt.Sprintf("%dm", sec/60)
	}
	return fmt.Sprintf("%ds", sec)
}

// ---- Bucle principal ----

func runPoller(src Source, every time.Duration, out chan<- Snapshot, poke <-chan struct{}, stop <-chan struct{}) {
	t := time.NewTicker(every)
	defer t.Stop()
	poll := func() (sn Snapshot) {
		defer func() { // un fallo al interpretar una respuesta no debe tumbar la interfaz
			if r := recover(); r != nil {
				sn = Snapshot{Svc: svcOf(src), At: time.Now(), Err: fmt.Sprintf("error interno al sondear: %v", r)}
			}
		}()
		return src.Poll()
	}
	do := func() {
		select {
		case out <- poll():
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

func (a *App) run(srcs []Source) {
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
	snapCh := make(chan Snapshot, 4)
	stop := make(chan struct{})
	defer close(stop)
	a.snapCh = snapCh
	for _, src := range srcs {
		a.startPoller(src)
	}
	defer func() {
		for svc := range a.pollers {
			a.stopPoller(svc)
		}
	}()
	a.startupChecks()
	a.startSys(stop)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	beat()
	a.layout()
	a.draw()
	for !a.quit {
		beat()
		select {
		case ev, ok := <-evCh:
			if !ok {
				return
			}
			a.handle(ev)
		case sn := <-snapCh:
			a.apply(sn)
		case <-tick.C:
			a.tickDaemon()
		}
		a.layout()
		a.draw()
	}
}
