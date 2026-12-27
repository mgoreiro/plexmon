// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
)

const version = "0.1.0"

type Config struct {
	URL      string
	Token    string
	TokenSrc string
	Interval time.Duration
	Demo     bool
	Port     int
	Theme    string
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

var reToken = regexp.MustCompile(`PlexOnlineToken="([^"]+)"`)

// findLocalToken busca el token en el Preferences.xml del propio servidor
// (solo lectura, solo en esta máquina; el token nunca se muestra ni se envía a otro host).
func findLocalToken() (token, src string) {
	home, _ := os.UserHomeDir()
	const rel = "Plex Media Server/Preferences.xml"
	cands := []string{
		filepath.Join(home, "Library/Application Support", rel),
		"/var/lib/plexmediaserver/Library/Application Support/" + rel,
		"/var/snap/plexmediaserver/common/Library/Application Support/" + rel,
		filepath.Join(home, ".local/share/plex", rel),
	}
	if d := os.Getenv("PLEX_MEDIA_SERVER_APPLICATION_SUPPORT_DIR"); d != "" {
		cands = append([]string{filepath.Join(d, rel)}, cands...)
	}
	if runtime.GOOS == "darwin" {
		// En macOS las preferencias viven en un plist (posiblemente binario).
		out, err := exec.Command("defaults", "read", "com.plexapp.plexmediaserver", "PlexOnlineToken").Output()
		if t := strings.TrimSpace(string(out)); err == nil && t != "" {
			return t, "com.plexapp.plexmediaserver (defaults)"
		}
	}
	for _, p := range cands {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if m := reToken.FindSubmatch(b); m != nil {
			return string(m[1]), p
		}
	}
	return "", ""
}

func main() {
	var cfg Config
	showVer := flag.Bool("version", false, "muestra la versión")
	flag.StringVar(&cfg.URL, "url", envOr("PLEX_URL", "http://127.0.0.1:32400"), "URL del servidor Plex (o PLEX_URL)")
	flag.StringVar(&cfg.Token, "token", "", "X-Plex-Token (mejor usar PLEX_TOKEN; se autodetecta en el servidor local)")
	flag.DurationVar(&cfg.Interval, "interval", 2*time.Second, "intervalo de sondeo")
	flag.StringVar(&cfg.Theme, "theme", envOr("PLEX_THEME", ""), "tema de colores (por defecto oscuro): auto, turbo, xterm256, ansi, ambar, verde, oscuro")
	listThemes := flag.Bool("list-themes", false, "lista los temas y sale")
	flag.BoolVar(&cfg.Demo, "demo", false, "datos sintéticos, sin servidor Plex")
	flag.Parse()
	if *showVer {
		fmt.Println("plexmon", version, runtime.GOOS+"/"+runtime.GOARCH)
		return
	}
	if *listThemes {
		fmt.Println("auto      según los colores del terminal")
		for _, t := range themes {
			fmt.Printf("%-9s %s\n", t.name, t.label)
		}
		fmt.Println("\nColores propios: ", cfgPath())
		return
	}
	if cfg.Interval < 500*time.Millisecond {
		cfg.Interval = 500 * time.Millisecond
	}
	if cfg.Token == "" {
		cfg.Token = os.Getenv("PLEX_TOKEN")
	}
	if cfg.Token == "" && !cfg.Demo {
		cfg.Token, cfg.TokenSrc = findLocalToken()
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Host == "" {
		fmt.Fprintln(os.Stderr, "URL no válida:", cfg.URL)
		os.Exit(2)
	}
	cfg.Port = 32400
	if p, err := strconv.Atoi(u.Port()); err == nil {
		cfg.Port = p
	} else if u.Scheme == "https" {
		cfg.Port = 443
	}

	var src Source
	if cfg.Demo {
		src = NewDemoSource()
		cfg.URL = "(modo demo)"
	} else {
		src = NewPlexSource(cfg.URL, cfg.Token, cfg.Port)
	}

	s, err := tcell.NewScreen()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := s.Init(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	s.EnableMouse()
	s.SetTitle("Plex Monitor")
	app := newApp(s, cfg)
	app.run(src)
	s.Fini()
}
