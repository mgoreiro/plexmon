// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !darwin

package main

import (
	"errors"
	"runtime"
	"time"
)

// Solo se soportan Linux y macOS; en otros sistemas (desarrollo en Windows) no hay lectura de recursos.
func collectSys(_ *sysState, _ []string) SysStats {
	return SysStats{At: time.Now(), Cores: runtime.NumCPU(), Err: "recursos no disponibles en este sistema"}
}

func listMounts() []mountPt { return nil }

func diskUsage(string) (total, used, dev uint64, err error) {
	return 0, 0, 0, errors.New("no soportado")
}
