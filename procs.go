// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Consumo de los procesos de Plex y Navidrome: CPU (100 % = un núcleo, como top/ps) y memoria residente.

type ProcUse struct {
	Name string
	N    int // procesos
	CPU  float64
	RSS  uint64 // bytes
}

type procRow struct {
	PID  int
	CPU  float64
	RSS  uint64
	Comm string
}

// procGroup devuelve el grupo ("Plex", "Navidrome") al que pertenece un proceso, o "".
// Plex lanza «Plex Media Server», «Plex Transcoder», «Plex Script Host»...; plexmon no cuenta.
func procGroup(comm string) string {
	b := strings.ToLower(filepath.Base(strings.TrimSpace(comm)))
	switch {
	case strings.HasPrefix(b, "plex "), b == "plexmediaserver":
		return "Plex"
	case b == "navidrome":
		return "Navidrome"
	}
	return ""
}

func groupProcs(rows []procRow) []ProcUse {
	by := map[string]*ProcUse{}
	for _, r := range rows {
		g := procGroup(r.Comm)
		if g == "" {
			continue
		}
		u := by[g]
		if u == nil {
			u = &ProcUse{Name: g}
			by[g] = u
		}
		u.N++
		u.CPU += r.CPU
		u.RSS += r.RSS
	}
	out := make([]ProcUse, 0, len(by))
	for _, u := range by {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// parsePS lee `ps -axo pid=,pcpu=,rss=,comm=` (rss en KB; comm puede llevar espacios y ruta completa).
func parsePS(s string) []procRow {
	var out []procRow
	for _, ln := range strings.Split(s, "\n") {
		f := strings.Fields(ln)
		if len(f) < 4 {
			continue
		}
		pid, e1 := strconv.Atoi(f[0])
		cpu, e2 := strconv.ParseFloat(strings.Replace(f[1], ",", ".", 1), 64)
		rss, e3 := strconv.ParseUint(f[2], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		out = append(out, procRow{PID: pid, CPU: cpu, RSS: rss * 1024, Comm: strings.Join(f[3:], " ")})
	}
	return out
}

// parseProcPIDStat lee /proc/<pid>/stat: nombre, ticks de CPU (usuario+sistema) y páginas residentes.
// El nombre va entre paréntesis y puede contener espacios y paréntesis.
func parseProcPIDStat(s string) (comm string, ticks, rssPages uint64, ok bool) {
	i, j := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if i < 0 || j < i {
		return
	}
	comm = s[i+1 : j]
	f := strings.Fields(s[j+1:])
	if len(f) < 22 {
		return
	}
	ut, e1 := strconv.ParseUint(f[11], 10, 64)
	st, e2 := strconv.ParseUint(f[12], 10, 64)
	rs, e3 := strconv.ParseUint(f[21], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil {
		return "", 0, 0, false
	}
	return comm, ut + st, rs, true
}
