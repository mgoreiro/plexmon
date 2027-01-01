// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"math"
	"time"

	"github.com/gdamore/tcell/v2"
)

// sysEvent lleva a la interfaz una lectura de recursos desde segundo plano.
type sysEvent struct {
	t time.Time
	s SysStats
}

func (e *sysEvent) When() time.Time { return e.t }

func (a *App) onSysEvent(e *sysEvent) {
	a.sys, a.sysHave = e.s, true
	if e.s.Err == "" {
		a.sysHist = append(a.sysHist, e.s)
		if len(a.sysHist) > 60 {
			a.sysHist = a.sysHist[len(a.sysHist)-60:]
		}
	}
}

// spark dibuja una serie 0-100 con bloques de ocho niveles.
func spark(vals []float64, w int) string {
	const lv = "▁▂▃▄▅▆▇█"
	rs := []rune(lv)
	if len(vals) > w {
		vals = vals[len(vals)-w:]
	}
	out := make([]rune, 0, len(vals))
	for _, v := range vals {
		i := int(math.Max(0, math.Min(100, v))/100*float64(len(rs)-1) + 0.5)
		out = append(out, rs[i])
	}
	return string(out)
}

// startSys arranca el muestreo de recursos (datos sintéticos en modo demo).
func (a *App) startSys(stop <-chan struct{}) {
	post := func(s SysStats) { _ = a.s.PostEvent(&sysEvent{t: time.Now(), s: s}) }
	if a.cfg.Demo {
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				post(demoSys(time.Now()))
				select {
				case <-t.C:
				case <-stop:
					return
				}
			}
		}()
		return
	}
	mon := NewSysMonitor(diskPaths(dataDirFor(a.cfg.DataDir, false))...)
	go mon.Run(10*time.Second, stop, post)
}

func demoSys(now time.Time) SysStats {
	x := float64(now.Unix())
	return SysStats{At: now, Cores: 8, HaveCPU: true, CPU: 35 + 25*math.Sin(x/7), HaveLoad: true,
		Load: [3]float64{2.1, 1.8, 1.5}, MemTotal: 16 << 30, MemUsed: uint64(9.5 * (1 << 30)),
		Disks: []DiskUse{{Path: "/", Total: 500 << 30, Used: 310 << 30}}}
}

// sysStyle colorea por nivel de uso.
func sysStyle(p float64) tcell.Style {
	switch {
	case p >= 90:
		return stBad
	case p >= 75:
		return stWarn
	}
	return stOK
}

// sysSummary: texto corto para la ventana Servidor ("CPU 23% · RAM 61% · Disco 48%").
func (a *App) sysSummary() (string, tcell.Style) {
	if !a.sysHave {
		return "… midiendo", stDim
	}
	s := a.sys
	if s.Err != "" {
		return "no disponible", stDim
	}
	worst := 0.0
	txt := ""
	add := func(k string, p float64) {
		if txt != "" {
			txt += " · "
		}
		txt += fmt.Sprintf("%s %.0f%%", k, p)
		worst = math.Max(worst, p)
	}
	if s.HaveCPU {
		add("CPU", s.CPU)
	}
	if s.MemTotal > 0 {
		add("RAM", s.MemPct())
	}
	dp := 0.0
	for _, d := range s.Disks {
		dp = math.Max(dp, d.Pct())
	}
	if len(s.Disks) > 0 {
		add("Disco", dp)
	}
	return txt, sysStyle(worst)
}

func (a *App) openSysDlg() { a.openDlg(dlgSys) }

func (a *App) sysKey(e *tcell.EventKey) {
	switch e.Key() {
	case tcell.KeyEsc, tcell.KeyEnter:
		a.closeDlg()
	case tcell.KeyRune:
		if lower(e.Rune()) == 'c' {
			a.closeDlg()
		}
	}
}

func (a *App) drawSys(c *canvas) {
	nd := 0
	if a.sysHave {
		nd = min(len(a.sys.Disks), 8) + len(a.sys.Procs)
	}
	w, h := min(70, a.W-2), min(a.H-2, 15+max(1, nd))
	r := a.dialogBox(c, w, h, "Recursos del servidor")
	dim := sty(cDGray, cLGray)
	row := r.y + 2
	bw := max(10, min(30, w-36))
	meter := func(k string, p float64, detail string) {
		c.str(r.x+3, row, k, stDlg)
		c.str(r.x+11, row, bar(p, bw), sysStyle(p))
		c.strMax(r.x+12+bw, row, w-15-bw, fmt.Sprintf("%5.1f%%  %s", p, detail), stDlg, false)
		row++
	}
	if !a.sysHave {
		c.str(r.x+3, row, "Midiendo...", dim)
	} else if s := a.sys; s.Err != "" {
		c.strMax(r.x+3, row, w-6, s.Err, sty(cRed, cLGray), false)
	} else {
		if s.HaveCPU {
			meter("CPU", s.CPU, fmt.Sprintf("%d núcleos", s.Cores))
		} else {
			c.str(r.x+3, row, "CPU       midiendo...", dim)
			row++
		}
		if s.HaveLoad {
			c.str(r.x+3, row, "Carga", stDlg)
			c.str(r.x+11, row, fmt.Sprintf("%.2f · %.2f · %.2f  (1/5/15 min)", s.Load[0], s.Load[1], s.Load[2]), stDlg)
			row++
		}
		if s.MemTotal > 0 {
			meter("RAM", s.MemPct(), fmtSize(s.MemUsed)+" de "+fmtSize(s.MemTotal))
		}
		for _, p := range s.Procs {
			c.str(r.x+3, row, p.Name, stDlg)
			c.strMax(r.x+11, row, w-14, fmt.Sprintf("CPU %.0f%% (100%% = un núcleo) · RAM %s · %d proc.", p.CPU, fmtSize(p.RSS), p.N), stDlg, false)
			row++
		}
		for i, d := range s.Disks {
			if i >= 8 {
				break
			}
			meter("Disco", d.Pct(), fmtSize(d.Used)+" de "+fmtSize(d.Total)+" "+d.Path)
		}
	}
	if len(a.sysHist) > 1 && h >= 17 {
		var cpu, mem []float64
		for _, s := range a.sysHist {
			cpu, mem = append(cpu, s.CPU), append(mem, s.MemPct())
		}
		c.str(r.x+3, r.y+h-7, "CPU", dim)
		c.strMax(r.x+11, r.y+h-7, w-14, spark(cpu, w-14), stOK, false)
		c.str(r.x+3, r.y+h-6, "RAM", dim)
		c.strMax(r.x+11, r.y+h-6, w-14, spark(mem, w-14), stOK, false)
	}
	c.strMax(r.x+3, r.y+h-4, w-6, "Se actualiza cada 10 s · Esc: cerrar", dim, false)
	a.buttons(c, r, r.y+h-3, []string{"Cerrar"}, []func(){a.closeDlg})
}
