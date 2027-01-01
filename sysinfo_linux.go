// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	"os"
	"runtime"
	"time"
)

func collectSys(st *sysState, paths []string) SysStats {
	s := SysStats{At: time.Now(), Cores: runtime.NumCPU()}
	ok := false
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		if idle, total, good := parseProcStat(string(raw)); good {
			ok = true
			if st.have && total > st.total {
				dt, di := float64(total-st.total), float64(idle-st.idle)
				s.CPU, s.HaveCPU = max(0, min(100, 100*(1-di/dt))), true
			}
			st.idle, st.total, st.have = idle, total, true
		}
	}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		if t, u, good := parseMeminfo(string(raw)); good {
			s.MemTotal, s.MemUsed, ok = t, u, true
		}
	}
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		s.Load, s.HaveLoad = parseLoad(string(raw))
	}
	s.Disks = collectDisks(paths)
	if !ok && len(s.Disks) == 0 {
		s.Err = "no se pudieron leer los recursos (/proc)"
	}
	return s
}
