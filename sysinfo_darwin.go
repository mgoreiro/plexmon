// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package main

import (
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func sysOut(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

func listMounts() []mountPt {
	out, err := sysOut(5*time.Second, "mount")
	if err != nil {
		return nil
	}
	return parseMountsDarwin(out)
}

func collectSys(_ *sysState, paths []string) SysStats {
	s := SysStats{At: time.Now(), Cores: runtime.NumCPU()}
	ok := false
	// La primera muestra de top es el acumulado desde el arranque: se toma la segunda (tarda ~1 s).
	if out, err := sysOut(10*time.Second, "top", "-l", "2", "-n", "0", "-s", "1"); err == nil {
		if v, good := parseTopCPU(out); good {
			s.CPU, s.HaveCPU, ok = v, true, true
		}
	}
	if out, err := sysOut(5*time.Second, "sysctl", "-n", "hw.memsize"); err == nil {
		if total, e := strconv.ParseUint(strings.TrimSpace(out), 10, 64); e == nil {
			s.MemTotal, ok = total, true
			if vm, err := sysOut(5*time.Second, "vm_stat"); err == nil {
				if used, good := parseVMStat(vm); good {
					s.MemUsed = min(used, total)
				}
			}
		}
	}
	if out, err := sysOut(5*time.Second, "sysctl", "-n", "vm.loadavg"); err == nil {
		s.Load, s.HaveLoad = parseLoad(out)
	}
	if out, err := sysOut(5*time.Second, "ps", "-axo", "pid=,pcpu=,rss=,comm="); err == nil {
		s.Procs = groupProcs(parsePS(out))
	}
	s.Disks = collectDisks(paths)
	if !ok && len(s.Disks) == 0 {
		s.Err = "no se pudieron leer los recursos (top/vm_stat)"
	}
	return s
}
