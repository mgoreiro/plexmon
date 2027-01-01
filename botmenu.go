// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type btn struct{ text, data string }
type kb [][]btn

func (k kb) json() string {
	rows := make([][]map[string]string, 0, len(k))
	for _, r := range k {
		var row []map[string]string
		for _, b := range r {
			row = append(row, map[string]string{"text": b.text, "callback_data": b.data})
		}
		rows = append(rows, row)
	}
	out, _ := json.Marshal(map[string]any{"inline_keyboard": rows})
	return string(out)
}

var home = []btn{{"🏠 Menú", "m"}}

// ---- Envío con teclado / edición en el sitio ----

func (b *Bot) sendKB(chat int64, text string, k kb) error {
	v := url.Values{"chat_id": {strconv.FormatInt(chat, 10)}, "text": {text}, "parse_mode": {"HTML"}, "disable_web_page_preview": {"true"}}
	if k != nil {
		v.Set("reply_markup", k.json())
	}
	return b.call("sendMessage", v, nil)
}

// show muestra una pantalla de menú: edita el mensaje del botón pulsado o, si no se puede, envía uno nuevo.
func (b *Bot) show(chat, msgID int64, text string, k kb) {
	if len(text) > 4000 {
		text = text[:4000]
	}
	if msgID != 0 {
		err := b.call("editMessageText", url.Values{"chat_id": {strconv.FormatInt(chat, 10)}, "message_id": {strconv.FormatInt(msgID, 10)},
			"text": {text}, "parse_mode": {"HTML"}, "disable_web_page_preview": {"true"}, "reply_markup": {k.json()}}, nil)
		if err == nil || strings.Contains(fmt.Sprint(err), "not modified") {
			return
		}
	}
	if err := b.sendKB(chat, text, k); err != nil {
		b.logErr("menú: %v", err)
	}
}

func (b *Bot) registerCommands() error {
	cmds := []map[string]string{
		{"command": "menu", "description": "Menú del bot"},
		{"command": "resumen", "description": "Resumen de tráfico"},
		{"command": "ahora", "description": "Tráfico en curso"},
		{"command": "grafica", "description": "Gráficas por servicio"},
		{"command": "recursos", "description": "CPU, RAM, disco y consumo de Plex/Navidrome"},
		{"command": "exportar", "description": "Exportar el historial a CSV"},
		{"command": "id", "description": "Id de este chat"},
		{"command": "ayuda", "description": "Ayuda"},
	}
	raw, _ := json.Marshal(cmds)
	return b.call("setMyCommands", url.Values{"commands": {string(raw)}}, nil)
}

// ---- Pantallas ----

func (b *Bot) mainKB() kb {
	return kb{
		{{"📊 Resumen", "r"}, {"📡 Ahora", "n"}},
		{{"📈 Gráficas", "g"}, {"⏰ Programación", "s"}},
		{{"🔔 Avisos", "w"}, {"⚙️ Configuración", "c"}},
		{{"🖥 Recursos", "x"}, {"📤 Exportar", "e"}},
		{{"❓ Ayuda", "h"}},
	}
}

const mainText = "🤖 <b>Plex Monitor</b>\nElige una opción:"

var weekNames = []string{"dom", "lun", "mar", "mié", "jue", "vie", "sáb"}

func fmtNext(t time.Time) string {
	return weekNames[t.Weekday()] + t.Format(" 02/01 15:04")
}

// describeReport: "Diario 08:00 · resumen de 24 h · con gráficas".
func describeReport(r ReportSpec, s schedule) string {
	var p string
	switch s.kind {
	case 0:
		p = fmt.Sprintf("Diario %02d:%02d", s.hour, s.min)
	case 1:
		p = fmt.Sprintf("Semanal %s %02d:%02d", weekNames[s.weekday], s.hour, s.min)
	default:
		p = "Cada " + describeWindow(s.every)
	}
	p += " · resumen de " + describeWindow(s.window)
	if s.charts {
		p += " · con gráficas"
	}
	return p
}

func (b *Bot) scheduleView(now time.Time) (string, kb) {
	sc, rs, paused := b.snapshotSched()
	b.smu.Lock()
	override := b.override
	b.smu.Unlock()
	var sb strings.Builder
	sb.WriteString("⏰ <b>Programación de informes</b>\n")
	if paused {
		sb.WriteString("⏸ <b>Pausados</b>: no se enviará ninguno hasta reanudar\n")
	}
	if len(rs) == 0 {
		sb.WriteString("\nNo hay informes programados.\n")
	}
	k := kb{}
	for i, r := range rs {
		fmt.Fprintf(&sb, "\n<b>%d.</b> %s\n", i+1, html.EscapeString(describeReport(r, sc[i])))
		if !paused {
			fmt.Fprintf(&sb, "    próximo: %s\n", fmtNext(sc[i].next(now)))
		}
		k = append(k, []btn{{fmt.Sprintf("📤 Enviar %d ahora", i+1), "s:t:" + strconv.Itoa(i)}, {fmt.Sprintf("🗑 Borrar %d", i+1), "s:d:" + strconv.Itoa(i)}})
	}
	row := []btn{{"➕ Añadir", "s:a"}}
	if paused {
		row = append(row, btn{"▶️ Reanudar", "s:p"})
	} else if len(rs) > 0 {
		row = append(row, btn{"⏸ Pausar", "s:p"})
	}
	k = append(k, row)
	last := []btn{}
	if override {
		last = append(last, btn{"↩ Valores del fichero", "s:r"})
	}
	k = append(k, append(last, home...))
	src := "plexmon.json"
	if override {
		src = "editada desde Telegram"
	}
	fmt.Fprintf(&sb, "\n<i>Origen: %s</i>", src)
	return sb.String(), k
}

// configView resume la configuración (sin token ni contraseñas).
func (b *Bot) configView(now time.Time) string {
	sc, rs, paused := b.snapshotSched()
	m := b.meta
	var sb strings.Builder
	sb.WriteString("⚙️ <b>Configuración</b>\n\n")
	fmt.Fprintf(&sb, "• Versión: %s\n", html.EscapeString(m.Version))
	if !m.Started.IsZero() {
		fmt.Fprintf(&sb, "• Daemon activo desde hace %s\n", fmtSpan(now.Sub(m.Started)))
	}
	fmt.Fprintf(&sb, "• Servicios: %s\n", html.EscapeString(strings.Join(labelsOf(b.order), ", ")))
	if m.NaviURL != "" {
		fmt.Fprintf(&sb, "• Navidrome: %s\n", html.EscapeString(m.NaviURL))
	}
	if m.Interval > 0 {
		fmt.Fprintf(&sb, "• Sondeo cada %s · historial %d días\n", m.Interval, m.Retention)
	}
	if m.DataDir != "" {
		fmt.Fprintf(&sb, "• Datos: <code>%s</code>\n", html.EscapeString(m.DataDir))
	}
	if m.ConfigFile != "" {
		fmt.Fprintf(&sb, "• Fichero: <code>%s</code>\n", html.EscapeString(m.ConfigFile))
	}
	fmt.Fprintf(&sb, "• Chats autorizados: %d (los gestiona plexmon.json)\n", len(b.chats))
	st := "activos"
	if paused {
		st = "⏸ pausados"
	}
	b.smu.Lock()
	nt := b.notify
	b.smu.Unlock()
	fmt.Fprintf(&sb, "• Avisos de reproducción: Plex %s · Navidrome %s\n", onOff(nt.Plex), onOff(nt.Navidrome))
	fmt.Fprintf(&sb, "• Alertas: %s\n", b.alertsSummary())
	fmt.Fprintf(&sb, "• Informes: %d, %s\n", len(rs), st)
	for i, r := range rs {
		fmt.Fprintf(&sb, "    %d. %s\n", i+1, html.EscapeString(describeReport(r, sc[i])))
	}
	return sb.String()
}

// ---- Asistente para programar un informe ----

type draft struct {
	step    string // tipo | dia | hora | cada | ventana | graf
	kind    string // d | w | e
	weekday int
	clock   string
	every   string
	window  string
	charts  bool
	at      time.Time
}

func (d *draft) spec() ReportSpec {
	sch := d.clock
	switch d.kind {
	case "w":
		sch = weekNames[d.weekday] + " " + d.clock
	case "e":
		sch = "every " + d.every
	}
	return ReportSpec{Schedule: strings.NewReplacer("é", "e", "á", "a").Replace(sch), Window: d.window, Charts: d.charts}
}

func chunk(bs []btn, n int) kb {
	var k kb
	for i := 0; i < len(bs); i += n {
		k = append(k, bs[i:min(i+n, len(bs))])
	}
	return k
}

func cancelRow() []btn { return []btn{{"✖ Cancelar", "a:x"}} }

func (b *Bot) draftScreen(chat, msgID int64) {
	d := b.drafts[chat]
	if d == nil {
		return
	}
	d.at = time.Now()
	var text string
	var k kb
	switch d.step {
	case "tipo":
		text = "➕ <b>Nuevo informe</b>\n¿Con qué frecuencia?"
		k = kb{{{"📅 Cada día", "a:t:d"}, {"🗓 Cada semana", "a:t:w"}, {"🔁 Cada N horas", "a:t:e"}}, cancelRow()}
	case "dia":
		text = "🗓 ¿Qué día de la semana?"
		var bs []btn
		for _, i := range []int{1, 2, 3, 4, 5, 6, 0} {
			bs = append(bs, btn{weekNames[i], "a:w:" + strconv.Itoa(i)})
		}
		k = append(chunk(bs, 4), cancelRow())
	case "hora":
		text = "🕗 ¿A qué hora? Elige una o escribe <code>HH:MM</code>"
		var bs []btn
		for _, h := range []string{"06:00", "08:00", "09:00", "12:00", "18:00", "21:00", "22:00", "23:30"} {
			bs = append(bs, btn{h, "a:h:" + h})
		}
		k = append(chunk(bs, 4), cancelRow())
	case "cada":
		text = "🔁 ¿Cada cuánto? Elige o escribe una duración (<code>90m</code>, <code>4h</code>; mínimo 5m)"
		var bs []btn
		for _, h := range []string{"1h", "2h", "3h", "6h", "12h"} {
			bs = append(bs, btn{h, "a:e:" + h})
		}
		k = append(chunk(bs, 5), cancelRow())
	case "ventana":
		text = "📊 ¿Qué período resume cada informe? Elige o escribe uno (<code>24h</code>, <code>7d</code>, <code>hoy</code>…)"
		k = kb{{{"= frecuencia", "a:v:auto"}, {"6h", "a:v:6h"}, {"24h", "a:v:24h"}}, {{"7d", "a:v:7d"}, {"30d", "a:v:30d"}}, cancelRow()}
	case "graf":
		text = "📈 ¿Adjuntar una gráfica por servicio?"
		k = kb{{{"✅ Sí", "a:c:1"}, {"No", "a:c:0"}}, cancelRow()}
	case "ok":
		sp := d.spec()
		sc, err := parseSchedule(sp)
		if err != nil {
			text = "⚠️ " + err.Error()
			k = kb{cancelRow()}
			break
		}
		text = fmt.Sprintf("✅ <b>Confirmar</b>\n%s\nPróximo envío: %s", html.EscapeString(describeReport(sp, sc)), fmtNext(sc.next(time.Now())))
		k = kb{{{"💾 Guardar", "a:ok"}}, cancelRow()}
	}
	b.show(chat, msgID, text, k)
}

// draftText procesa texto libre dentro del asistente (hora, duración, período).
func (b *Bot) draftText(chat int64, text string) bool {
	d := b.drafts[chat]
	if d == nil {
		return false
	}
	if time.Since(d.at) > 30*time.Minute {
		delete(b.drafts, chat)
		return false
	}
	text = strings.TrimSpace(text)
	switch d.step {
	case "hora":
		if !reClock.MatchString(text) {
			_ = b.sendText(chat, "⚠️ Escribe la hora como <code>HH:MM</code> (por ejemplo 07:30)")
			return true
		}
		var h, m int
		fmt.Sscanf(text, "%d:%d", &h, &m)
		if h > 23 || m > 59 {
			_ = b.sendText(chat, "⚠️ Hora fuera de rango")
			return true
		}
		d.clock, d.step = fmt.Sprintf("%02d:%02d", h, m), "ventana"
	case "cada":
		dur, err := parseWindow(text, time.Now())
		if err != nil || dur < 5*time.Minute {
			_ = b.sendText(chat, "⚠️ Duración no válida (por ejemplo <code>4h</code> o <code>90m</code>, mínimo 5m)")
			return true
		}
		d.every, d.step = text, "ventana"
	case "ventana":
		if _, err := parseWindow(text, time.Now()); err != nil {
			_ = b.sendText(chat, "⚠️ "+html.EscapeString(err.Error()))
			return true
		}
		d.window, d.step = text, "graf"
	default:
		return false
	}
	b.draftScreen(chat, 0)
	return true
}

func (b *Bot) draftCallback(chat, msgID int64, parts []string) {
	d := b.drafts[chat]
	if d == nil && parts[0] != "t" {
		b.show(chat, msgID, "La sesión de programación ha caducado.", kb{home})
		return
	}
	arg := strings.Join(parts[1:], ":") // la hora lleva ":" (a:h:09:00)
	switch parts[0] {
	case "x":
		delete(b.drafts, chat)
		text, k := b.scheduleView(time.Now())
		b.show(chat, msgID, text, k)
		return
	case "t": // inicio del asistente: a:t:<tipo>; sin tipo = empezar
		if arg == "" {
			b.drafts[chat] = &draft{step: "tipo", at: time.Now()}
			b.draftScreen(chat, msgID)
			return
		}
		if d == nil {
			b.show(chat, msgID, "La sesión de programación ha caducado.", kb{home})
			return
		}
		d.kind = arg
		d.step = map[string]string{"d": "hora", "w": "dia", "e": "cada"}[arg]
	case "w":
		n, err := strconv.Atoi(arg)
		if err != nil || n < 0 || n > 6 {
			return
		}
		d.weekday, d.step = n, "hora"
	case "h":
		if !reClock.MatchString(arg) {
			return
		}
		d.clock, d.step = arg, "ventana"
	case "e":
		d.every, d.step = arg, "ventana"
	case "v":
		d.window = ""
		if arg != "auto" {
			d.window = arg
		}
		d.step = "graf"
	case "c":
		d.charts, d.step = arg == "1", "ok"
	case "ok":
		sp := d.spec()
		_, rs, _ := b.snapshotSched()
		if err := b.applyReports(append(rs, sp), true); err != nil {
			b.show(chat, msgID, "⚠️ "+html.EscapeString(err.Error()), kb{home})
			return
		}
		delete(b.drafts, chat)
		text, k := b.scheduleView(time.Now())
		b.show(chat, msgID, "✅ Informe guardado.\n\n"+text, k)
		return
	}
	b.draftScreen(chat, msgID)
}

// ---- Callbacks ----

func (b *Bot) answer(id, text string) {
	v := url.Values{"callback_query_id": {id}}
	if text != "" {
		v.Set("text", text)
	}
	_ = b.call("answerCallbackQuery", v, nil)
}

// HandleCallback atiende la pulsación de un botón del menú.
func (b *Bot) HandleCallback(chat, msgID int64, cbID, data string, now time.Time) {
	if !b.chats[chat] {
		b.answer(cbID, "Chat no autorizado")
		return
	}
	b.answer(cbID, "")
	p := strings.Split(data, ":")
	switch p[0] {
	case "m":
		delete(b.drafts, chat)
		b.show(chat, msgID, mainText, b.mainKB())
	case "h":
		b.show(chat, msgID, botHelp, kb{home})
	case "r": // resumen: r = elegir período, r:<período> = enviar
		if len(p) == 1 {
			b.show(chat, msgID, "📊 <b>Resumen de tráfico</b>\n¿De qué período?", kb{
				{{"1h", "r:1h"}, {"6h", "r:6h"}, {"24h", "r:24h"}, {"7d", "r:7d"}, {"30d", "r:30d"}},
				{{"Hoy", "r:hoy"}}, home})
			return
		}
		w, err := parseWindow(p[1], now)
		if err != nil {
			return
		}
		b.show(chat, msgID, b.summaryText(w, now), kb{{{"📊 Otro período", "r"}, {"📈 Gráficas", "g:all:" + p[1]}}, home})
	case "n":
		snaps, cur := b.store.Live()
		b.show(chat, msgID, formatNow(b.order, snaps, cur), kb{{{"🔄 Actualizar", "n"}}, home})
	case "g": // g = servicio, g:<svc> = período, g:<svc>:<período> = enviar
		if len(p) == 1 {
			row := []btn{}
			for _, sv := range b.order {
				row = append(row, btn{svcLabel[sv], "g:" + sv})
			}
			b.show(chat, msgID, "📈 <b>Gráficas</b>\n¿De qué servicio?", kb{append(row, btn{"Todos", "g:all"}), home})
			return
		}
		if len(p) == 2 {
			b.show(chat, msgID, "📈 ¿Qué período?", kb{{{"1h", "g:" + p[1] + ":1h"}, {"6h", "g:" + p[1] + ":6h"}, {"24h", "g:" + p[1] + ":24h"}, {"7d", "g:" + p[1] + ":7d"}}, {{"30d", "g:" + p[1] + ":30d"}}, home})
			return
		}
		w, err := parseWindow(p[2], now)
		if err != nil {
			return
		}
		svcs := b.order
		if p[1] != "all" {
			if !contains(b.order, p[1]) {
				return
			}
			svcs = []string{p[1]}
		}
		b.charts(chat, svcs, w, now)
		_ = b.sendKB(chat, "¿Algo más?", b.mainKB())
	case "x": // recursos: x = ver, x:<período> = gráfica
		if len(p) > 1 {
			if w, err := parseWindow(p[1], now); err == nil {
				b.resChart(chat, w, now)
				_ = b.sendKB(chat, "¿Algo más?", b.mainKB())
			}
			return
		}
		b.show(chat, msgID, b.sysText(), kb{{{"📈 1h", "x:1h"}, {"📈 6h", "x:6h"}, {"📈 24h", "x:24h"}, {"📈 7d", "x:7d"}}, {{"🔄 Actualizar", "x"}}, home})
	case "e": // exportar: e = elegir período, e:<período> = enviar
		if len(p) == 1 {
			b.show(chat, msgID, "📤 <b>Exportar historial</b> (CSV de tráfico y de recursos)\n¿De qué período?", kb{{{"24h", "e:24h"}, {"7d", "e:7d"}, {"30d", "e:30d"}}, home})
			return
		}
		if w, err := parseWindow(p[1], now); err == nil {
			b.exportTo(chat, w, now)
			_ = b.sendKB(chat, "¿Algo más?", b.mainKB())
		}
	case "w": // avisos: w = ver, w:<servicio> = alternar
		if len(p) > 1 {
			if err := b.toggleNotify(p[1]); err != nil {
				b.answer(cbID, "No se pudo guardar: "+err.Error())
			}
		}
		txt, k := b.notifyView()
		b.show(chat, msgID, txt, k)
	case "c":
		b.show(chat, msgID, b.configView(now), kb{{{"⏰ Programación", "s"}}, home})
	case "s":
		b.scheduleCallback(chat, msgID, p[1:], now)
	case "a":
		b.draftCallback(chat, msgID, p[1:])
	}
}

func (b *Bot) scheduleCallback(chat, msgID int64, p []string, now time.Time) {
	back := func(prefix string) {
		text, k := b.scheduleView(now)
		b.show(chat, msgID, prefix+text, k)
	}
	if len(p) == 0 {
		back("")
		return
	}
	sc, rs, paused := b.snapshotSched()
	idx := -1
	if len(p) > 1 {
		idx, _ = strconv.Atoi(p[1])
	}
	switch p[0] {
	case "a":
		b.draftCallback(chat, msgID, []string{"t"})
	case "p":
		if err := b.setPaused(!paused); err != nil {
			back("⚠️ " + html.EscapeString(err.Error()) + "\n\n")
			return
		}
		back("")
	case "t":
		if idx < 0 || idx >= len(sc) {
			return
		}
		b.sendReportTo(chat, sc[idx], now)
		_ = b.sendKB(chat, "📤 Informe enviado.", kb{{{"⏰ Programación", "s"}}, home})
	case "d":
		if idx < 0 || idx >= len(rs) {
			return
		}
		rest := append(append([]ReportSpec{}, rs[:idx]...), rs[idx+1:]...)
		if err := b.applyReports(rest, true); err != nil {
			back("⚠️ " + html.EscapeString(err.Error()) + "\n\n")
			return
		}
		back("🗑 Informe borrado.\n\n")
	case "r":
		if err := b.resetReports(b.fileReports); err != nil {
			back("⚠️ " + html.EscapeString(err.Error()) + "\n\n")
			return
		}
		back("↩ Programación restablecida a plexmon.json.\n\n")
	}
}

func (b *Bot) sendReportTo(chat int64, s schedule, now time.Time) {
	if err := b.sendText(chat, b.summaryText(s.window, now)); err != nil {
		b.logErr("informe: %v", err)
		return
	}
	if s.charts {
		b.charts(chat, b.order, s.window, now)
	}
}

// safeURL quita usuario y contraseña de una URL antes de mostrarla.
func safeURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	return u.String()
}
