// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"fmt"
	"html"
	"log"
	"math"
	"mime/multipart"
	"strconv"
	"strings"
	"time"
)

// ---- Configuración de las alertas ----

// AlertsCfg ("telegram": {"alerts": {...}} en plexmon.json). Todo se avisa solo a los chats autorizados.
//   - wan_mbps: avisa si el tráfico WAN se mantiene por encima de este valor (0 o ausente: desactivado).
//   - disk_pct: avisa si algún volumen supera este % de uso (por defecto 90; 0 lo desactiva).
//   - update_check: avisa una vez de cada versión nueva publicada (por defecto sí; false lo desactiva; consulta
//     GitHub una vez al día sin enviar ningún dato).
type AlertsCfg struct {
	WANMbps     float64 `json:"wan_mbps"`
	DiskPct     *int    `json:"disk_pct,omitempty"`
	UpdateCheck *bool   `json:"update_check,omitempty"`
}

func (a AlertsCfg) diskLimit() int {
	if a.DiskPct == nil {
		return 90
	}
	return *a.DiskPct
}

func (a AlertsCfg) updateOn() bool { return a.UpdateCheck == nil || *a.UpdateCheck }

// ---- Envío de avisos ----

func (b *Bot) alert(msg string) {
	go b.broadcast(func(chat int64) error { return b.sendText(chat, msg) })
}

// ObserveResources recibe cada lectura de recursos y avisa cuando un volumen se llena (y cuando se recupera).
func (b *Bot) ObserveResources(s SysStats) {
	limit := b.alerts.diskLimit()
	if limit <= 0 || s.Err != "" {
		return
	}
	var msgs []string
	b.nmu.Lock()
	if b.diskHigh == nil {
		b.diskHigh = map[string]bool{}
	}
	for _, d := range s.Disks {
		p := d.Pct()
		switch was := b.diskHigh[d.Path]; {
		case p >= float64(limit) && !was:
			b.diskHigh[d.Path] = true
			msgs = append(msgs, fmt.Sprintf("💾 <b>Disco casi lleno</b>: <code>%s</code> al %.0f%% (%s libres de %s)",
				html.EscapeString(d.Path), p, fmtSize(d.Total-d.Used), fmtSize(d.Total)))
		case was && p < float64(limit)-3:
			b.diskHigh[d.Path] = false
			msgs = append(msgs, fmt.Sprintf("💾 <code>%s</code> vuelve a %.0f%% de uso.", html.EscapeString(d.Path), p))
		}
	}
	b.nmu.Unlock()
	for _, m := range msgs {
		b.alert(m)
	}
}

// checkWAN avisa si el tráfico WAN total se mantiene por encima del límite (3 comprobaciones seguidas, ≥5 s entre ellas).
func (b *Bot) checkWAN() {
	limit := b.alerts.WANMbps
	if limit <= 0 || b.store == nil {
		return
	}
	now := time.Now()
	b.nmu.Lock()
	if now.Sub(b.wanAt) < 5*time.Second {
		b.nmu.Unlock()
		return
	}
	b.wanAt = now
	b.nmu.Unlock()
	_, cur := b.store.Live()
	var bps float64
	for _, c := range cur {
		bps += c[1]
	}
	b.wanStep(bps*8/1e6, limit)
}

// wanStep aplica una lectura de tráfico WAN (Mb/s) a la lógica de aviso.
func (b *Bot) wanStep(mbps, limit float64) {
	var msg string
	b.nmu.Lock()
	switch {
	case mbps >= limit:
		b.wanHits++
		if b.wanHits >= 3 && !b.wanHigh {
			b.wanHigh = true
			msg = fmt.Sprintf("📡 <b>Tráfico WAN alto</b>: %.1f Mb/s (límite %.0f Mb/s)", mbps, limit)
		}
	case mbps < limit*0.9:
		b.wanHits = 0
		if b.wanHigh {
			b.wanHigh = false
			msg = fmt.Sprintf("📡 El tráfico WAN baja a %.1f Mb/s.", mbps)
		}
	}
	b.nmu.Unlock()
	if msg != "" {
		b.alert(msg)
	}
}

// HistoryResult avisa cuando falla la escritura del historial y cuando se recupera.
func (b *Bot) HistoryResult(err error) {
	var msg string
	b.nmu.Lock()
	switch {
	case err != nil && !b.histBad:
		b.histBad = true
		msg = "⚠️ <b>No se puede escribir el historial</b>: " + html.EscapeString(b.clean(err).Error())
	case err == nil && b.histBad:
		b.histBad = false
		msg = "✅ El historial vuelve a escribirse."
	}
	b.nmu.Unlock()
	if msg != "" {
		b.alert(msg)
	}
}

// checkNewVersion avisa una vez de cada versión publicada posterior a la instalada.
func (b *Bot) checkNewVersion() {
	rel, err := checkUpdate()
	if err != nil {
		b.logErr("comprobación de versión: %v", err)
		return
	}
	if !newerVersion(rel.Tag, version) {
		return
	}
	b.smu.Lock()
	seen := b.notified == rel.Tag
	b.notified = rel.Tag
	b.smu.Unlock()
	if seen {
		return
	}
	if err := b.saveState(false); err != nil {
		log.Printf("telegram: no se pudo guardar la versión avisada: %v", err)
	}
	b.alert(fmt.Sprintf("🆕 <b>Versión %s disponible</b> (instalada: %s).\nActualiza desde la TUI (Ctrl-U) o con <code>./install-daemon.sh -y</code>.\nhttps://github.com/%s/releases/tag/%s",
		html.EscapeString(strings.TrimPrefix(rel.Tag, "v")), html.EscapeString(version), updateRepo, html.EscapeString(rel.Tag)))
}

func (b *Bot) updateLoop(stop <-chan struct{}) {
	if !b.alerts.updateOn() {
		return
	}
	wait := 2 * time.Minute
	for {
		select {
		case <-stop:
			return
		case <-time.After(wait):
		}
		b.checkNewVersion()
		wait = 24 * time.Hour
	}
}

// ---- Recursos con histórico ----

// resCharts envía la gráfica de CPU, RAM y disco del período.
func (b *Bot) resChart(chat int64, window time.Duration, now time.Time) {
	from := now.Add(-window)
	recs := LoadResources(b.stateDir, from, now)
	if len(recs) == 0 {
		_ = b.sendText(chat, "Todavía no hay historial de recursos en ese período (lo graba el daemon cada minuto).")
		return
	}
	n := min(120, max(2, int(window.Minutes())))
	cpu, mem, disk := bucketResources(recs, from, now, n)
	var cs, ms, dm float64
	for _, r := range recs {
		cs += r.CPU
		ms += r.Mem
		dm = math.Max(dm, r.Disk)
	}
	cap := fmt.Sprintf("últimas %s · CPU media %.0f%% · RAM media %.0f%% · disco máx. %.0f%%", describeWindow(window),
		cs/float64(len(recs)), ms/float64(len(recs)), dm)
	img, err := renderLines("Recursos del servidor", cap, []lineSeries{{"CPU", chCPU, cpu}, {"RAM", chRAM, mem}, {"Disco", chDisk, disk}}, from, now)
	if err != nil {
		_ = b.sendText(chat, "No hay datos suficientes para la gráfica.")
		return
	}
	if err := b.sendPhoto(chat, img, cap); err != nil {
		b.logErr("envío de gráfica: %v", err)
	}
}

// ---- Exportar CSV ----

func (b *Bot) sendDocument(chat int64, name string, data []byte, caption string) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("chat_id", strconv.FormatInt(chat, 10))
	_ = w.WriteField("caption", caption)
	fw, _ := w.CreateFormFile("document", name)
	_, _ = fw.Write(data)
	_ = w.Close()
	return b.do("sendDocument", w.FormDataContentType(), &buf, nil)
}

func exportTraffic(dir string, from, to time.Time) (csv []byte, rows int) {
	var sb strings.Builder
	sb.WriteString("fecha_utc,servicio,bytes_lan,bytes_wan,pico_bytes_s,max_reproducciones\n")
	for d := from.UTC().Truncate(24 * time.Hour); !d.After(to); d = d.Add(24 * time.Hour) {
		forEachLine(histFile(dir, d.Unix()), func(min int64, svc string, m MinRec) {
			if min*60 < from.Unix() || min*60 > to.Unix() {
				return
			}
			fmt.Fprintf(&sb, "%s,%s,%.0f,%.0f,%.0f,%d\n", time.Unix(min*60, 0).UTC().Format("2006-01-02 15:04"), svc, m.Lan, m.Wan, m.Peak, m.Streams)
			rows++
		})
	}
	return []byte(sb.String()), rows
}

func exportResources(dir string, from, to time.Time) (csv []byte, rows int) {
	var sb strings.Builder
	sb.WriteString("fecha_utc,cpu_pct,ram_pct,disco_max_pct,plex_cpu_pct,plex_ram_bytes,navidrome_cpu_pct,navidrome_ram_bytes\n")
	for _, r := range LoadResources(dir, from, to) {
		fmt.Fprintf(&sb, "%s,%.1f,%.1f,%.1f,%.1f,%.0f,%.1f,%.0f\n", time.Unix(r.Min*60, 0).UTC().Format("2006-01-02 15:04"),
			r.CPU, r.Mem, r.Disk, r.PlexCPU, r.PlexRSS, r.NaviCPU, r.NaviRSS)
		rows++
	}
	return []byte(sb.String()), rows
}

// exportTo envía el historial de tráfico y el de recursos del período como ficheros CSV (fechas en UTC).
func (b *Bot) exportTo(chat int64, window time.Duration, now time.Time) {
	from := now.Add(-window)
	tag := from.UTC().Format("20060102") + "-" + now.UTC().Format("20060102")
	sent := 0
	if data, n := exportTraffic(b.stateDir, from, now); n > 0 {
		if err := b.sendDocument(chat, "plexmon-trafico-"+tag+".csv", data, fmt.Sprintf("Tráfico por minuto · %d filas", n)); err != nil {
			b.logErr("exportación: %v", err)
		}
		sent++
	}
	if data, n := exportResources(b.stateDir, from, now); n > 0 {
		if err := b.sendDocument(chat, "plexmon-recursos-"+tag+".csv", data, fmt.Sprintf("Recursos por minuto · %d filas", n)); err != nil {
			b.logErr("exportación: %v", err)
		}
		sent++
	}
	if sent == 0 {
		_ = b.sendText(chat, "No hay historial en ese período.")
	}
}

// alertsSummary: estado de las alertas para la pantalla de configuración del bot.
func (b *Bot) alertsSummary() string {
	var p []string
	if b.alerts.WANMbps > 0 {
		p = append(p, fmt.Sprintf("WAN > %.0f Mb/s", b.alerts.WANMbps))
	}
	if l := b.alerts.diskLimit(); l > 0 {
		p = append(p, fmt.Sprintf("disco > %d%%", l))
	}
	if b.alerts.updateOn() {
		p = append(p, "versión nueva")
	}
	p = append(p, "caída de servicios", "fallos del historial")
	return strings.Join(p, " · ")
}
