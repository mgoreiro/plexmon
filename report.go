// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ReportSpec: un informe periódico del bot de Telegram.
//
//	schedule: "08:00" (diario) · "mon 09:00" / "lun 09:00" (semanal) · "every 6h" / "cada 6h" (intervalo)
//	window:   período que resume ("24h", "7d", "90m", "1w"); por defecto, el propio período
//	charts:   adjunta también una gráfica por servicio
type ReportSpec struct {
	Schedule string `json:"schedule"`
	Window   string `json:"window,omitempty"`
	Charts   bool   `json:"charts,omitempty"`
}

const maxWindow = 365 * 24 * time.Hour

var reDur = regexp.MustCompile(`^(\d+)\s*(m|min|h|d|w)$`)

// parseWindow interpreta "24h", "7d", "90m", "1w" y las palabras hora, día, semana, mes, hoy.
func parseWindow(s string, now time.Time) (time.Duration, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "hora":
		return time.Hour, nil
	case "dia", "día":
		return 24 * time.Hour, nil
	case "semana":
		return 7 * 24 * time.Hour, nil
	case "mes":
		return 30 * 24 * time.Hour, nil
	case "hoy":
		mid := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		return max(now.Sub(mid), 10*time.Minute), nil
	}
	m := reDur.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("período no válido %q (use p. ej. 1h, 24h, 7d, 30d, hoy)", s)
	}
	n, _ := strconv.Atoi(m[1])
	unit := map[string]time.Duration{"m": time.Minute, "min": time.Minute, "h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}[m[2]]
	d := time.Duration(n) * unit
	if d < time.Minute || d > maxWindow {
		return 0, fmt.Errorf("período fuera de rango (1 min – 365 d): %q", s)
	}
	return d, nil
}

// describeWindow: "24 h", "7 d", "90 min".
func describeWindow(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0 && d > 48*time.Hour:
		return fmt.Sprintf("%d d", int(d/(24*time.Hour)))
	case d%time.Hour == 0:
		return fmt.Sprintf("%d h", int(d/time.Hour))
	}
	return fmt.Sprintf("%d min", int(d/time.Minute))
}

// ---- Planificación ----

type schedule struct {
	kind    int // 0 diario, 1 semanal, 2 intervalo
	hour    int
	min     int
	weekday time.Weekday
	every   time.Duration
	window  time.Duration
	charts  bool
	label   string
}

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
	"dom": time.Sunday, "lun": time.Monday, "mar": time.Tuesday, "mie": time.Wednesday, "mié": time.Wednesday,
	"jue": time.Thursday, "vie": time.Friday, "sab": time.Saturday, "sáb": time.Saturday,
}

var reClock = regexp.MustCompile(`^(\d{1,2}):(\d{2})$`)

func parseSchedule(spec ReportSpec) (schedule, error) {
	sc := schedule{charts: spec.Charts, label: strings.TrimSpace(spec.Schedule)}
	f := strings.Fields(strings.ToLower(spec.Schedule))
	bad := fmt.Errorf("horario no válido %q (use \"08:00\", \"mon 09:00\" o \"every 6h\")", spec.Schedule)
	clock := func(s string) bool {
		m := reClock.FindStringSubmatch(s)
		if m == nil {
			return false
		}
		sc.hour, _ = strconv.Atoi(m[1])
		sc.min, _ = strconv.Atoi(m[2])
		return sc.hour < 24 && sc.min < 60
	}
	switch {
	case len(f) == 1 && clock(f[0]):
		sc.kind, sc.window = 0, 24*time.Hour
	case len(f) == 2 && weekdays[f[0]] != 0 || len(f) == 2 && f[0] == "sun" || len(f) == 2 && f[0] == "dom":
		if !clock(f[1]) {
			return sc, bad
		}
		sc.kind, sc.weekday, sc.window = 1, weekdays[f[0]], 7*24*time.Hour
	case len(f) == 2 && (f[0] == "every" || f[0] == "cada"):
		d, err := parseWindow(f[1], time.Now())
		if err != nil || d < 5*time.Minute {
			return sc, bad
		}
		sc.kind, sc.every, sc.window = 2, d, d
	default:
		return sc, bad
	}
	if spec.Window != "" {
		w, err := parseWindow(spec.Window, time.Now())
		if err != nil {
			return sc, err
		}
		sc.window = w
	}
	return sc, nil
}

// next devuelve el primer disparo estrictamente posterior a `after` (hora local).
func (s schedule) next(after time.Time) time.Time {
	if s.kind == 2 {
		return after.Add(s.every)
	}
	at := func(d time.Time) time.Time {
		return time.Date(d.Year(), d.Month(), d.Day(), s.hour, s.min, 0, 0, after.Location())
	}
	t := at(after)
	for i := 0; i < 8; i++ {
		if t.After(after) && (s.kind == 0 || t.Weekday() == s.weekday) {
			return t
		}
		t = at(t.AddDate(0, 0, 1))
	}
	return t
}

// ---- Formato de los mensajes ----

func fmtStamp(unix int64) string { return time.Unix(unix, 0).Format("02/01 15:04") }

func formatSummary(sums []Summary, from, to time.Time) string {
	var b strings.Builder
	win := to.Sub(from).Round(time.Minute)
	fmt.Fprintf(&b, "📊 <b>Resumen de tráfico</b> · últimas %s\n<i>%s → %s</i>\n", describeWindow(win),
		from.Format("02/01 15:04"), to.Format("02/01 15:04"))
	var tot float64
	for _, s := range sums {
		name := svcLabel[s.Svc]
		sum := s.Lan + s.Wan
		tot += sum
		fmt.Fprintf(&b, "\n<b>%s</b> — %s\n", html.EscapeString(name), fmtBytes(sum))
		if s.Minutes == 0 {
			b.WriteString("  sin datos en este período\n")
			continue
		}
		fmt.Fprintf(&b, "  LAN %s · WAN %s\n", fmtBytes(s.Lan), fmtBytes(s.Wan))
		fmt.Fprintf(&b, "  media %s · pico %s (%s) · máx. %d stream(s)\n",
			fmtRate(sum/float64(s.Minutes*60)), fmtRate(s.Peak), fmtStamp(s.PeakAt), s.MaxStreams)
		if want := int(win / time.Minute); s.Minutes < want*9/10 {
			fmt.Fprintf(&b, "  ⚠️ datos de %s de %s\n", describeWindow(time.Duration(s.Minutes)*time.Minute), describeWindow(win))
		}
	}
	if len(sums) > 1 {
		fmt.Fprintf(&b, "\n<b>Total</b>: %s\n", fmtBytes(tot))
	}
	return b.String()
}

func formatNow(order []string, snaps map[string]Snapshot, cur map[string][2]float64) string {
	var b strings.Builder
	b.WriteString("📡 <b>Tráfico en curso</b>\n")
	for _, sv := range order {
		sn, ok := snaps[sv]
		fmt.Fprintf(&b, "\n")
		switch {
		case !ok:
			fmt.Fprintf(&b, "⚪ <b>%s</b> — sin datos todavía\n", svcLabel[sv])
			continue
		case !sn.Online:
			fmt.Fprintf(&b, "🔴 <b>%s</b> — %s\n", svcLabel[sv], html.EscapeString(firstNonEmpty(sn.Err, "sin conexión")))
		default:
			fmt.Fprintf(&b, "🟢 <b>%s</b> — %d reproducción(es)\n", svcLabel[sv], len(sn.Sessions))
		}
		c := cur[sv]
		fmt.Fprintf(&b, "  LAN %s · WAN %s · %d conexión(es) TCP\n", fmtRate(c[0]), fmtRate(c[1]), len(sn.Conns))
		for _, s := range sn.Sessions {
			st := map[string]string{"playing": "▶", "paused": "⏸", "buffering": "⏳"}[s.State]
			fmt.Fprintf(&b, "  %s %s — %s (%s) · %s · %.1f Mb/s\n", st, html.EscapeString(s.User),
				html.EscapeString(trunc(s.Title, 48)), html.EscapeString(firstNonEmpty(s.Player, "-")), s.Mode, float64(s.Kbps)/1000)
		}
	}
	return b.String()
}

const botHelp = `🤖 <b>Plex Monitor</b>

/menu — menú con botones (informes, avisos, configuración, programación)
/resumen [período] — resumen de tráfico (por defecto 24h)
/ahora — tráfico y reproducciones en curso
/grafica [servicio] [período] — gráfica por servicio (plex, navidrome o todos)
/recursos [período] — CPU, RAM, discos y consumo de Plex/Navidrome (con período, también gráfica)
/exportar [período] — historial de tráfico y de recursos en CSV (por defecto 24h)
/id — muestra el id de este chat
/ayuda — esta ayuda

Períodos: <code>1h</code> <code>24h</code> <code>7d</code> <code>30d</code> <code>90m</code> <code>hoy</code> <code>semana</code> <code>mes</code>
Ejemplos: <code>/resumen 7d</code> · <code>/grafica plex 6h</code>`

// ---- Texto editable de los informes (formulario de la TUI) ----
//
// Formato: "08:00 24h grafica; lun 09:00 7d; cada 6h".  Cada informe es: horario [período] [grafica].

func isChartWord(s string) bool {
	switch strings.ToLower(s) {
	case "grafica", "gráfica", "graf", "g", "+g", "charts", "chart":
		return true
	}
	return false
}

// formatReports convierte los informes a una línea editable.
func formatReports(rs []ReportSpec) string {
	var parts []string
	for _, r := range rs {
		p := r.Schedule
		if r.Window != "" {
			p += " " + r.Window
		}
		if r.Charts {
			p += " grafica"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "; ")
}

// parseReports interpreta la línea del formulario y valida cada informe.
func parseReports(s string) ([]ReportSpec, error) {
	var out []ReportSpec
	for _, part := range strings.Split(s, ";") {
		f := strings.Fields(part)
		if len(f) == 0 {
			continue
		}
		n := 1
		if len(f) > 1 && !reClock.MatchString(f[0]) {
			n = 2 // "lun 09:00" o "cada 6h"
		}
		spec := ReportSpec{Schedule: strings.Join(f[:n], " ")}
		for _, w := range f[n:] {
			switch {
			case isChartWord(w):
				spec.Charts = true
			case spec.Window == "":
				spec.Window = w
			default:
				return nil, fmt.Errorf("informe %q: sobra %q", strings.TrimSpace(part), w)
			}
		}
		if _, err := parseSchedule(spec); err != nil {
			return nil, fmt.Errorf("informe %q: %w", strings.TrimSpace(part), err)
		}
		out = append(out, spec)
	}
	return out, nil
}

// parseChatIDs admite ids separados por comas, espacios o punto y coma. Los grupos son negativos.
func parseChatIDs(s string) ([]int64, error) {
	var out []int64
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		id, err := strconv.ParseInt(w, 10, 64)
		if err != nil || id == 0 {
			return nil, fmt.Errorf("id de chat no válido: %q (debe ser numérico; escriba /id al bot)", w)
		}
		out = append(out, id)
	}
	return out, nil
}

func formatChatIDs(ids []int64) string {
	var p []string
	for _, id := range ids {
		p = append(p, strconv.FormatInt(id, 10))
	}
	return strings.Join(p, ", ")
}
