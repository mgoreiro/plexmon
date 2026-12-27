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

const version = "0.3.0"

type Config struct {
	URL        string
	Token      string
	TokenSrc   string
	Interval   time.Duration
	Demo       bool
	Port       int
	Theme      string
	NaviURL    string
	NaviUser   string
	NaviPass   string
	Telegram   TelegramCfg
	DataDir    string
	Retention  int
	ConfigPath string
	ConfigFile string // ruta del fichero cargado (informativo)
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

// registerFlags define las opciones comunes a la TUI y al daemon.
func registerFlags(fs *flag.FlagSet, cfg *Config) {
	fs.StringVar(&cfg.URL, "url", "", "URL de Plex (o PLEX_URL; por defecto http://127.0.0.1:32400)")
	fs.StringVar(&cfg.Token, "token", "", "X-Plex-Token (mejor PLEX_TOKEN; se autodetecta en el servidor local)")
	fs.StringVar(&cfg.NaviURL, "navidrome-url", "", "URL de Navidrome (o NAVIDROME_URL); activa su monitorización")
	fs.StringVar(&cfg.DataDir, "data-dir", "", "directorio del historial (o PLEXMON_DATA)")
	fs.StringVar(&cfg.ConfigPath, "config", "", "fichero de configuración plexmon.json")
	fs.DurationVar(&cfg.Interval, "interval", 0, "intervalo de sondeo (por defecto 2s)")
}

// resolve combina opciones, variables de entorno y fichero de configuración
// (prioridad: opción > entorno > fichero > valor por defecto).
func resolve(cfg *Config, needToken bool) error {
	fc, path, err := loadFileCfg(cfg.ConfigPath)
	if err != nil {
		return err
	}
	cfg.ConfigFile = path
	cfg.URL = firstNonEmpty(cfg.URL, os.Getenv("PLEX_URL"), fc.Plex.URL, "http://127.0.0.1:32400")
	cfg.Token = firstNonEmpty(cfg.Token, os.Getenv("PLEX_TOKEN"), fc.Plex.Token)
	if cfg.Token != "" {
		cfg.TokenSrc = "config"
	} else if needToken {
		cfg.Token, cfg.TokenSrc = findLocalToken()
	}
	cfg.NaviURL = firstNonEmpty(cfg.NaviURL, os.Getenv("NAVIDROME_URL"), fc.Navidrome.URL)
	cfg.NaviUser = firstNonEmpty(cfg.NaviUser, os.Getenv("NAVIDROME_USER"), fc.Navidrome.User)
	cfg.NaviPass = firstNonEmpty(cfg.NaviPass, os.Getenv("NAVIDROME_PASSWORD"), fc.Navidrome.Password)
	cfg.Telegram = fc.Telegram
	cfg.Telegram.Token = firstNonEmpty(os.Getenv("PLEXMON_TELEGRAM_TOKEN"), fc.Telegram.Token)
	cfg.DataDir = firstNonEmpty(cfg.DataDir, os.Getenv("PLEXMON_DATA"), fc.DataDir)
	if cfg.Retention = fc.RetentionDays; cfg.Retention == 0 {
		cfg.Retention = 365
	}
	if cfg.Interval == 0 && fc.IntervalS > 0 {
		cfg.Interval = time.Duration(fc.IntervalS * float64(time.Second))
	}
	if cfg.Interval == 0 {
		cfg.Interval = 2 * time.Second
	}
	cfg.Interval = max(cfg.Interval, 500*time.Millisecond)
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("URL no válida: %s", cfg.URL)
	}
	cfg.Port = 32400
	if p, err := strconv.Atoi(u.Port()); err == nil {
		cfg.Port = p
	} else if u.Scheme == "https" {
		cfg.Port = 443
	}
	return nil
}

func buildSources(cfg Config) []Source {
	if cfg.Demo {
		return []Source{NewDemoSource(), NewDemoNavidrome()}
	}
	srcs := []Source{NewPlexSource(cfg.URL, cfg.Token, cfg.Port)}
	if cfg.NaviURL != "" {
		srcs = append(srcs, NewNavidromeSource(cfg.NaviURL, cfg.NaviUser, cfg.NaviPass))
	}
	return srcs
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "daemon" {
		fs := flag.NewFlagSet("daemon", flag.ExitOnError)
		var cfg Config
		registerFlags(fs, &cfg)
		fs.BoolVar(&cfg.Demo, "demo", false, "datos sintéticos (para probar el historial)")
		_ = fs.Parse(os.Args[2:])
		if err := resolve(&cfg, true); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if err := runDaemon(cfg, buildSources(cfg)); err != nil {
			fmt.Fprintln(os.Stderr, "plexmon daemon:", err)
			os.Exit(1)
		}
		return
	}

	var cfg Config
	registerFlags(flag.CommandLine, &cfg)
	flag.StringVar(&cfg.Theme, "theme", envOr("PLEX_THEME", ""), "tema de colores (por defecto oscuro): auto, turbo, xterm256, ansi, ambar, verde, oscuro")
	listThemes := flag.Bool("list-themes", false, "lista los temas y sale")
	showVer := flag.Bool("version", false, "muestra la versión")
	flag.BoolVar(&cfg.Demo, "demo", false, "datos sintéticos, sin servidor Plex")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Uso: plexmon [opciones]\n     plexmon daemon [opciones]   (registra el historial sin interfaz)\n\n")
		flag.PrintDefaults()
	}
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
	if err := resolve(&cfg, !cfg.Demo); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if cfg.Demo {
		cfg.URL = "(modo demo)"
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
	app.run(buildSources(cfg))
	s.Fini()
}
