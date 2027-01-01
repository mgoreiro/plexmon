// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"html"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Recursos del servidor (CPU, RAM, disco) sin dependencias externas ni cgo:
// Linux lee /proc y statfs; macOS usa top, vm_stat, sysctl y statfs.

type DiskUse struct {
	Path        string
	Total, Used uint64
}

func (d DiskUse) Pct() float64 { return pct(d.Used, d.Total) }

type SysStats struct {
	At       time.Time
	CPU      float64 // % de uso total (0-100)
	HaveCPU  bool
	Cores    int
	Load     [3]float64 // carga media 1, 5 y 15 min
	HaveLoad bool
	MemTotal uint64
	MemUsed  uint64
	Disks    []DiskUse
	Procs    []ProcUse // Plex y Navidrome, si se encuentran sus procesos
	Err      string    // nada se ha podido leer
}

func (s SysStats) MemPct() float64 { return pct(s.MemUsed, s.MemTotal) }

func pct(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(used) * 100 / float64(total)
}

// fmtSize: 1536 MiB → "1.5 GB" (potencias de 1024, como el resto de la interfaz).
func fmtSize(b uint64) string {
	switch {
	case b >= 1<<40:
		return fmt.Sprintf("%.1f TB", float64(b)/(1<<40))
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(b)/(1<<20))
	}
	return fmt.Sprintf("%d KB", b>>10)
}

// sysState guarda las lecturas anteriores necesarias para calcular la CPU por diferencia.
type sysState struct {
	idle, total uint64
	have        bool
	procTicks   map[int]uint64 // ticks de CPU por pid en la lectura anterior (Linux)
	procAt      time.Time
}

// SysMonitor muestrea los recursos en segundo plano y guarda la última lectura.
type SysMonitor struct {
	paths []string
	cmu   sync.Mutex // serializa collect (usa sysState)
	st    sysState
	mu    sync.Mutex
	last  SysStats
	have  bool
}

func NewSysMonitor(paths ...string) *SysMonitor { return &SysMonitor{paths: paths} }

func (m *SysMonitor) Sample() SysStats {
	m.cmu.Lock()
	s := collectSys(&m.st, m.paths)
	m.cmu.Unlock()
	m.mu.Lock()
	m.last, m.have = s, true
	m.mu.Unlock()
	return s
}

func (m *SysMonitor) Latest() (SysStats, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last, m.have
}

// Run muestrea cada `every` hasta que se cierre stop; on (si no es nil) recibe cada lectura.
func (m *SysMonitor) Run(every time.Duration, stop <-chan struct{}, on func(SysStats)) {
	emit := func() SysStats {
		s := m.Sample()
		if on != nil {
			on(s)
		}
		return s
	}
	if s := emit(); !s.HaveCPU && s.Err == "" { // la CPU necesita dos lecturas
		select {
		case <-time.After(time.Second):
			emit()
		case <-stop:
			return
		}
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			emit()
		case <-stop:
			return
		}
	}
}

// diskPaths: la raíz y, si está en otro volumen, el directorio de datos.
func diskPaths(dataDir string) []string {
	paths := []string{"/"}
	if runtime.GOOS == "windows" {
		paths = nil
	}
	if dataDir != "" {
		paths = append(paths, dataDir)
	}
	return paths
}

// collectDisks mide todas las unidades montadas más las rutas indicadas (p. ej. el directorio de datos),
// una sola vez por volumen. La raíz va primero y el resto por ruta.
func collectDisks(extra []string) []DiskUse {
	pts := listMounts()
	for _, p := range extra {
		pts = append(pts, mountPt{Path: p})
	}
	var out []DiskUse
	seen := map[uint64]bool{}
	for _, m := range pts {
		if len(out) >= maxDisks {
			break
		}
		total, used, dev, err := diskUsageTimeout(m.Path, 3*time.Second)
		if err != nil || total == 0 || seen[dev] {
			continue
		}
		seen[dev] = true
		out = append(out, DiskUse{Path: m.Path, Total: total, Used: used})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Path == "/") != (out[j].Path == "/") {
			return out[i].Path == "/"
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// ---- Analizadores (comunes y probados en cualquier sistema) ----

// parseProcStat: primera línea "cpu  user nice system idle iowait irq softirq steal ...".
func parseProcStat(s string) (idle, total uint64, ok bool) {
	for _, ln := range strings.Split(s, "\n") {
		f := strings.Fields(ln)
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		for i, v := range f[1:] {
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return 0, 0, false
			}
			if i < 8 { // user..steal; guest ya va incluido en user
				total += n
			}
			if i == 3 || i == 4 { // idle + iowait
				idle += n
			}
		}
		return idle, total, true
	}
	return 0, 0, false
}

// parseMeminfo devuelve la memoria total y la realmente usada (total - disponible), en bytes.
func parseMeminfo(s string) (total, used uint64, ok bool) {
	var avail uint64
	var haveAvail bool
	var free, buffers, cached uint64
	for _, ln := range strings.Split(s, "\n") {
		f := strings.Fields(ln)
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		n *= 1024 // kB
		switch f[0] {
		case "MemTotal:":
			total = n
		case "MemAvailable:":
			avail, haveAvail = n, true
		case "MemFree:":
			free = n
		case "Buffers:":
			buffers = n
		case "Cached:":
			cached = n
		}
	}
	if total == 0 {
		return 0, 0, false
	}
	if !haveAvail { // kernels antiguos
		avail = free + buffers + cached
	}
	if avail > total {
		avail = total
	}
	return total, total - avail, true
}

var rePageSize = regexp.MustCompile(`page size of (\d+) bytes`)

// parseVMStat estima la memoria en uso en macOS como activa + cableada + comprimida
// (lo que Monitor de Actividad cuenta como «memoria usada» sin la caché de ficheros).
func parseVMStat(s string) (used uint64, ok bool) {
	page := uint64(4096)
	if m := rePageSize.FindStringSubmatch(s); m != nil {
		page, _ = strconv.ParseUint(m[1], 10, 64)
	}
	var pages uint64
	found := 0
	for _, ln := range strings.Split(s, "\n") {
		k, v, cut := strings.Cut(ln, ":")
		if !cut {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Pages active", "Pages wired down", "Pages occupied by compressor":
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), "."), 10, 64)
			if err == nil {
				pages += n
				found++
			}
		}
	}
	if found < 2 {
		return 0, false
	}
	return pages * page, true
}

var reTopCPU = regexp.MustCompile(`CPU usage:.*?([\d.,]+)% idle`)

// parseTopCPU toma la última línea "CPU usage: ... 91.6% idle" de `top -l 2` y devuelve el % de uso.
func parseTopCPU(s string) (float64, bool) {
	ms := reTopCPU.FindAllStringSubmatch(s, -1)
	if len(ms) == 0 {
		return 0, false
	}
	idle, err := strconv.ParseFloat(strings.Replace(ms[len(ms)-1][1], ",", ".", 1), 64)
	if err != nil || idle < 0 || idle > 100 {
		return 0, false
	}
	return 100 - idle, true
}

// parseLoad lee "0.52 0.58 0.59 ..." (Linux) o "{ 1.20 1.10 1.05 }" (macOS).
func parseLoad(s string) (l [3]float64, ok bool) {
	f := strings.Fields(strings.NewReplacer("{", " ", "}", " ").Replace(s))
	if len(f) < 3 {
		return l, false
	}
	for i := 0; i < 3; i++ {
		v, err := strconv.ParseFloat(strings.Replace(f[i], ",", ".", 1), 64)
		if err != nil {
			return l, false
		}
		l[i] = v
	}
	return l, true
}

// ---- Presentación ----

func bar(p float64, w int) string {
	n := int(p/100*float64(w) + 0.5)
	n = max(0, min(w, n))
	return strings.Repeat("█", n) + strings.Repeat("░", w-n)
}

// formatSys: texto para el bot de Telegram (HTML).
func formatSys(s SysStats) string {
	var b strings.Builder
	b.WriteString("🖥 <b>Recursos del servidor</b>\n")
	if s.Err != "" {
		fmt.Fprintf(&b, "\n⚠️ %s", html.EscapeString(s.Err))
		return b.String()
	}
	b.WriteString("\n")
	if s.HaveCPU {
		fmt.Fprintf(&b, "CPU    <code>%s %4.1f%%</code> · %d núcleos\n", bar(s.CPU, 10), s.CPU, s.Cores)
	} else {
		fmt.Fprintf(&b, "CPU    midiendo… · %d núcleos\n", s.Cores)
	}
	if s.HaveLoad {
		fmt.Fprintf(&b, "Carga  %.2f · %.2f · %.2f (1/5/15 min)\n", s.Load[0], s.Load[1], s.Load[2])
	}
	if s.MemTotal > 0 {
		fmt.Fprintf(&b, "RAM    <code>%s %4.1f%%</code> · %s de %s\n", bar(s.MemPct(), 10), s.MemPct(), fmtSize(s.MemUsed), fmtSize(s.MemTotal))
	}
	for _, p := range s.Procs {
		fmt.Fprintf(&b, "%-9s CPU %.0f%% · RAM %s (%d proc.)\n", html.EscapeString(p.Name), p.CPU, fmtSize(p.RSS), p.N)
	}
	for _, d := range s.Disks {
		fmt.Fprintf(&b, "Disco  <code>%s %4.1f%%</code> · %s de %s en <code>%s</code>\n", bar(d.Pct(), 10), d.Pct(),
			fmtSize(d.Used), fmtSize(d.Total), html.EscapeString(d.Path))
	}
	return strings.TrimRight(b.String(), "\n")
}
