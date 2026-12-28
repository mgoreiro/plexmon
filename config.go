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
	Telegram      TelegramCfg `json:"telegram"`
	DataDir       string      `json:"data_dir"`
	RetentionDays int         `json:"retention_days"`
	IntervalS     float64     `json:"interval_s"`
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

// defaultConfigPath es donde se crea plexmon.json si no existe ninguno (el del usuario).
func defaultConfigPath() string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "plexmon", "plexmon.json")
	}
	return ""
}

// writeNavidromeAt modifica solo el bloque "navidrome" del fichero, conservando el resto
// (incluidos campos desconocidos). Escritura atómica y permisos 0600.
func writeNavidromeAt(path, url, user, pass string) error {
	return writeSectionAt(path, "navidrome", map[string]any{"url": url, "user": user, "password": pass})
}

// writeSectionAt sustituye una sección de primer nivel de plexmon.json conservando el resto.
func writeSectionAt(path, key string, val any) error {
	doc := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &doc); err != nil {
			return fmt.Errorf("%s no es un JSON válido: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	doc[key] = val
	out, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".plexmon-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(out, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// saveNavidromeCfg guarda la configuración de Navidrome en el fichero cargado (o en el del usuario
// si no había ninguno o no se puede escribir). Devuelve la ruta realmente escrita y una nota opcional.
func saveNavidromeCfg(current, url, user, pass string) (written, note string, err error) {
	return saveSectionCfg(current, "navidrome", map[string]any{"url": url, "user": user, "password": pass})
}

// saveSectionCfg guarda una sección en el fichero cargado (o en el del usuario si no había ninguno o
// no se puede escribir). Devuelve la ruta realmente escrita y una nota opcional.
func saveSectionCfg(current, key string, val any) (written, note string, err error) {
	target := firstNonEmpty(current, defaultConfigPath())
	if target == "" {
		return "", "", fmt.Errorf("no hay directorio de configuración")
	}
	err = writeSectionAt(target, key, val)
	if err != nil && os.IsPermission(err) {
		if alt := defaultConfigPath(); alt != "" && alt != target {
			if err2 := writeSectionAt(alt, key, val); err2 == nil {
				return alt, fmt.Sprintf("sin permiso en %s; guardado en %s (el daemon del sistema no lo leerá)", target, alt), nil
			}
		}
	}
	if err != nil {
		return "", "", err
	}
	return target, "", nil
}
