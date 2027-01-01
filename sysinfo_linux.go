// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	"os"
	"runtime"
	"strconv"
	"time"
)

func listMounts() []mountPt {
	raw, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return nil
	}
	return parseMountsLinux(string(raw))
}

// collectProcs calcula la CPU de cada proceso por diferencia de ticks entre dos lecturas (100 ticks/s).
func collectProcs(st *sysState) []ProcUse {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	now := time.Now()
	page := uint64(os.Getpagesize())
	dt := now.Sub(st.procAt).Seconds()
	cur := map[int]uint64{}
	var rows []procRow
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		comm, ticks, rss, ok := parseProcPIDStat(string(raw))
		if !ok || procGroup(comm) == "" {
			continue
		}
		cur[pid] = ticks
		r := procRow{PID: pid, Comm: comm, RSS: rss * page}
		if prev, had := st.procTicks[pid]; had && dt > 0.2 && ticks >= prev {
			r.CPU = float64(ticks-prev) / 100 / dt * 100
		}
		rows = append(rows, r)
	}
	st.procTicks, st.procAt = cur, now
	return groupProcs(rows)
}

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
	s.Procs = collectProcs(st)
	s.Disks = collectDisks(paths)
	if !ok && len(s.Disks) == 0 {
		s.Err = "no se pudieron leer los recursos (/proc)"
	}
	return s
}
