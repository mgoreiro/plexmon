// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// DaemonInfo es el fichero de estado que el daemon escribe en su directorio de datos
// (daemon.json) cada pocos segundos; la TUI lo lee para mostrar si está vivo y qué hace.
type DaemonInfo struct {
	PID      int       `json:"pid"`
	Running  bool      `json:"running"`
	Version  string    `json:"version"`
	Started  time.Time `json:"started"`
	Updated  time.Time `json:"updated"`
	Services []string  `json:"services"`
	Config   string    `json:"config,omitempty"`
	Telegram string    `json:"telegram"`
	Problems []string  `json:"problems,omitempty"`
}

const (
	infoFile  = "daemon.json"
	infoFresh = 40 * time.Second // más antiguo que esto = el daemon no está escribiendo
)

func writeDaemonInfo(dir string, in DaemonInfo) error {
	b, _ := json.MarshalIndent(in, "", "  ")
	tmp, err := os.CreateTemp(dir, ".daemon-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_ = tmp.Chmod(0o644) // sin secretos: lo lee la TUI de cualquier usuario
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, infoFile))
}

// readDaemonInfo busca daemon.json en los directorios candidatos y devuelve el más reciente.
func readDaemonInfo(dirs ...string) (DaemonInfo, bool) {
	var best DaemonInfo
	found := false
	for _, d := range dirs {
		b, err := os.ReadFile(filepath.Join(d, infoFile))
		if err != nil {
			continue
		}
		var in DaemonInfo
		if json.Unmarshal(b, &in) != nil {
			continue
		}
		if !found || in.Updated.After(best.Updated) {
			best, found = in, true
		}
	}
	return best, found
}

// alive indica si el fichero de estado describe un daemon en marcha ahora mismo.
func (in DaemonInfo) alive(now time.Time) bool {
	return in.Running && now.Sub(in.Updated) < infoFresh && pidAlive(in.PID)
}

func candidateDataDirs(configured string) []string {
	if configured != "" {
		return []string{configured}
	}
	return []string{systemDataDir(), userDataDir()}
}
