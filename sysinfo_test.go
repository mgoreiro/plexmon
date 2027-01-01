// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestParseProcStat(t *testing.T) {
	idle, total, ok := parseProcStat("cpu  100 0 50 800 20 5 5 0 0 0\ncpu0 1 1 1 1 1 1 1 0 0 0\n")
	if !ok || idle != 820 || total != 980 {
		t.Errorf("idle=%d total=%d ok=%v", idle, total, ok)
	}
	if _, _, ok := parseProcStat("basura"); ok {
		t.Error("aceptó basura")
	}
}

func TestParseMeminfo(t *testing.T) {
	total, used, ok := parseMeminfo("MemTotal:       16000000 kB\nMemFree:         1000000 kB\nMemAvailable:    6000000 kB\nBuffers: 1 kB\n")
	if !ok || total != 16000000*1024 || used != 10000000*1024 {
		t.Errorf("total=%d used=%d", total, used)
	}
	// Sin MemAvailable se estima con libre + buffers + caché.
	_, used, _ = parseMeminfo("MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 100 kB\nCached: 300 kB\n")
	if used != 500*1024 {
		t.Errorf("sin MemAvailable: used=%d", used)
	}
}

func TestParseVMStat(t *testing.T) {
	out := `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                               12345.
Pages active:                            100000.
Pages inactive:                           90000.
Pages wired down:                         50000.
Pages occupied by compressor:             10000.
`
	used, ok := parseVMStat(out)
	if !ok || used != 160000*16384 {
		t.Errorf("used=%d ok=%v", used, ok)
	}
	if _, ok := parseVMStat("nada"); ok {
		t.Error("aceptó basura")
	}
}

func TestParseTopCPU(t *testing.T) {
	out := "Processes: 400\nCPU usage: 60.0% user, 30.0% sys, 10.0% idle\nfoo\nCPU usage: 5.26% user, 3.10% sys, 91.63% idle \n"
	v, ok := parseTopCPU(out)
	if !ok || math.Abs(v-8.37) > 0.001 {
		t.Errorf("cpu=%v ok=%v (debe usar la última muestra)", v, ok)
	}
	if _, ok := parseTopCPU("sin datos"); ok {
		t.Error("aceptó basura")
	}
}

func TestParseLoad(t *testing.T) {
	for _, in := range []string{"0.52 0.58 0.59 1/400 123", "{ 0.52 0.58 0.59 }", "{ 0,52 0,58 0,59 }"} {
		l, ok := parseLoad(in)
		if !ok || l != [3]float64{0.52, 0.58, 0.59} {
			t.Errorf("%q → %v %v", in, l, ok)
		}
	}
	if _, ok := parseLoad("x"); ok {
		t.Error("aceptó basura")
	}
}

func TestFormatSys(t *testing.T) {
	s := SysStats{CPU: 42.5, HaveCPU: true, Cores: 8, HaveLoad: true, Load: [3]float64{1, 2, 3},
		MemTotal: 16 << 30, MemUsed: 8 << 30, Disks: []DiskUse{{Path: "/srv/<x>", Total: 1 << 40, Used: 1 << 39}}}
	out := formatSys(s)
	for _, w := range []string{"CPU", "42.5%", "8 núcleos", "8.0 GB de 16.0 GB", "50.0%", "512.0 GB de 1.0 TB", "/srv/&lt;x&gt;"} {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q en %s", w, out)
		}
	}
	if !strings.Contains(formatSys(SysStats{Err: "roto"}), "roto") {
		t.Error("no muestra el error")
	}
}

func TestBotRecursos(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.Handle(42, "/recursos", time.Now())
	if !strings.Contains(lastText(f), "no disponibles") {
		t.Fatalf("sin monitor: %s", lastText(f))
	}
	b.sys = NewSysMonitor()
	b.sys.mu.Lock()
	b.sys.last, b.sys.have = demoSys(time.Now()), true
	b.sys.mu.Unlock()
	b.Handle(42, "/recursos", time.Now())
	if !strings.Contains(lastText(f), "Recursos del servidor") || !strings.Contains(lastText(f), "RAM") {
		t.Fatalf("/recursos: %s", lastText(f))
	}
	b.HandleCallback(42, 1, "cb", "x", time.Now())
	if !strings.Contains(lastText(f), "Disco") {
		t.Fatalf("botón: %s", lastText(f))
	}
}

func TestSysInTUI(t *testing.T) {
	isolate(t)
	a, s := newTestApp(t, Config{})
	s.SetSize(120, 40)
	a.layout()
	a.onSysEvent(&sysEvent{t: time.Now(), s: demoSys(time.Now())})
	a.draw()
	if txt, _ := a.sysSummary(); !strings.Contains(txt, "CPU") || !strings.Contains(txt, "RAM") || !strings.Contains(txt, "Disco") {
		t.Errorf("resumen: %q", txt)
	}
	a.onKey(tcell.NewEventKey(tcell.KeyCtrlR, 0, 0))
	if !a.dlg || a.dlgKind != dlgSys {
		t.Fatal("Ctrl-R no abre el diálogo")
	}
	a.draw()
	a.dlgKey(tcell.NewEventKey(tcell.KeyEsc, 0, 0))
	if a.dlg {
		t.Error("Esc no cierra")
	}
}

func TestCollectSysRealHost(t *testing.T) {
	m := NewSysMonitor(diskPaths(t.TempDir())...)
	s := m.Sample()
	if s.Cores == 0 {
		t.Error("sin núcleos")
	}
	if s.Err == "" && s.MemTotal == 0 && len(s.Disks) == 0 {
		t.Errorf("sin datos y sin error: %+v", s)
	}
}
