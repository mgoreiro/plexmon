// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// fileCfg es el fichero de configuración compartido por la TUI y el daemon (plexmon.json).
// Contiene credenciales: debe tener permisos 0600.
type fileCfg struct {
	Plex struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	} `json:"plex"`
	Navidrome struct {
		URL      string `json:"url"`
		User     string `json:"user"`
		Password string `json:"password"`
	} `json:"navidrome"`
	DataDir       string  `json:"data_dir"`
	RetentionDays int     `json:"retention_days"`
	IntervalS     float64 `json:"interval_s"`
}

func configCandidates(explicit string) []string {
	var c []string
	if explicit != "" {
		return []string{explicit}
	}
	if p := os.Getenv("PLEXMON_CONFIG"); p != "" {
		return []string{p}
	}
	c = append(c, "/etc/plexmon/plexmon.json")
	if d, err := os.UserConfigDir(); err == nil {
		c = append(c, filepath.Join(d, "plexmon", "plexmon.json"))
	}
	return c
}

// loadFileCfg lee el primer fichero de configuración que exista.
func loadFileCfg(explicit string) (fc fileCfg, path string, err error) {
	for _, p := range configCandidates(explicit) {
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			if explicit != "" || os.Getenv("PLEXMON_CONFIG") != "" {
				return fc, p, rerr
			}
			continue
		}
		if jerr := json.Unmarshal(b, &fc); jerr != nil {
			return fc, p, fmt.Errorf("%s: %w", p, jerr)
		}
		return fc, p, nil
	}
	return fc, "", nil
}

func systemDataDir() string {
	if runtime.GOOS == "darwin" {
		return "/usr/local/var/plexmon"
	}
	return "/var/lib/plexmon"
}

func userDataDir() string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "plexmon", "data")
	}
	return "plexmon-data"
}

func hasHistory(dir string) bool {
	m, _ := filepath.Glob(filepath.Join(dir, "traffic-*.csv"))
	return len(m) > 0
}

// dataDirFor decide dónde escribir (daemon) o leer (TUI) el historial.
func dataDirFor(configured string, write bool) string {
	if configured != "" {
		return configured
	}
	if write {
		if os.Geteuid() == 0 {
			return systemDataDir()
		}
		return userDataDir()
	}
	for _, d := range []string{systemDataDir(), userDataDir()} {
		if hasHistory(d) {
			return d
		}
	}
	return userDataDir()
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
