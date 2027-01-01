// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"html"
	"log"
	"strings"
	"time"
)

// NotifyCfg activa, por servicio, el aviso al bot cada vez que empieza una reproducción.
// Se define en plexmon.json ("telegram": {"notify": {"plex": true, "navidrome": false}}) y se puede
// cambiar desde el menú del bot (🔔 Avisos); lo elegido en el bot se guarda en bot-state.json.
type NotifyCfg struct {
	Plex      bool `json:"plex"`
	Navidrome bool `json:"navidrome"`
}

func (n NotifyCfg) on(svc string) bool {
	switch svc {
	case "plex":
		return n.Plex
	case "navidrome":
		return n.Navidrome
	}
	return false
}

func (n *NotifyCfg) set(svc string, v bool) {
	switch svc {
	case "plex":
		n.Plex = v
	case "navidrome":
		n.Navidrome = v
	}
}

// sessionKey identifica una reproducción. En Navidrome el índice de getNowPlaying no es estable,
// así que se usa usuario, reproductor y pista; en Plex, la sesión y el título (un episodio nuevo
// en la misma sesión cuenta como una reproducción nueva).
func sessionKey(s Session) string {
	if s.Svc == "navidrome" {
		return strings.Join([]string{s.Svc, s.User, s.Player, s.Title}, "|")
	}
	return strings.Join([]string{s.Svc, s.ID, s.Title}, "|")
}

// Observe recibe cada instantánea del daemon y avisa de las reproducciones que no estaban en la
// anterior. La primera lectura de cada servicio solo sirve de referencia (al arrancar el daemon no
// se avisa de lo que ya estaba sonando) y una lectura con error no cambia la referencia.
func (b *Bot) Observe(sn Snapshot) {
	b.observeHealth(sn)
	b.checkWAN()
	if !sn.Online {
		return
	}
	cur := make(map[string]bool, len(sn.Sessions))
	for _, s := range sn.Sessions {
		cur[sessionKey(s)] = true
	}
	b.nmu.Lock()
	prev, known := b.seen[sn.Svc]
	if b.seen == nil {
		b.seen = map[string]map[string]bool{}
	}
	b.seen[sn.Svc] = cur
	b.nmu.Unlock()
	if !known {
		return
	}
	b.smu.Lock()
	enabled := b.notify.on(sn.Svc)
	b.smu.Unlock()
	if !enabled {
		return
	}
	for _, s := range sn.Sessions {
		if prev[sessionKey(s)] {
			continue
		}
		msg := formatStart(s)
		go b.broadcast(func(chat int64) error { return b.sendText(chat, msg) })
	}
}

// formatStart: medio, cliente y ancho de banda de una reproducción que acaba de empezar.
func formatStart(s Session) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "▶️ <b>%s</b> — nueva reproducción\n", html.EscapeString(svcLabel[s.Svc]))
	fmt.Fprintf(&sb, "🎬 %s\n", html.EscapeString(trunc(firstNonEmpty(s.Title, "-"), 80)))
	client := firstNonEmpty(s.Player, s.Product, "-")
	if s.Product != "" && s.Product != s.Player {
		client += " (" + s.Product + ")"
	}
	if s.Platform != "" {
		client += " · " + s.Platform
	}
	fmt.Fprintf(&sb, "👤 %s · 📺 %s\n", html.EscapeString(firstNonEmpty(s.User, "-")), html.EscapeString(client))
	if s.Address != "" {
		net := "WAN"
		if s.Local {
			net = "LAN"
		}
		fmt.Fprintf(&sb, "🌐 %s (%s)\n", html.EscapeString(s.Address), net)
	}
	bw := "n/d"
	if s.Kbps > 0 {
		bw = fmt.Sprintf("%.1f Mb/s", float64(s.Kbps)/1000)
	}
	fmt.Fprintf(&sb, "📶 %s · %s", bw, html.EscapeString(firstNonEmpty(s.Mode, "-")))
	return sb.String()
}

// notifyView: texto y botones de la pantalla «🔔 Avisos» del menú.
func (b *Bot) notifyView() (string, kb) {
	b.smu.Lock()
	n := b.notify
	b.smu.Unlock()
	var sb strings.Builder
	sb.WriteString("🔔 <b>Avisos de reproducción</b>\nRecibirás un mensaje cuando empiece una reproducción, con el medio, el cliente y el ancho de banda.\n\n")
	var row []btn
	for _, sv := range b.order {
		st, act := "❌ desactivado", "activar"
		if n.on(sv) {
			st, act = "✅ activado", "desactivar"
		}
		fmt.Fprintf(&sb, "• %s: %s\n", svcLabel[sv], st)
		row = append(row, btn{svcLabel[sv] + ": " + act, "w:" + sv})
	}
	if len(b.order) == 0 {
		sb.WriteString("No hay servicios configurados.")
	}
	return sb.String(), kb{row, home}
}

func (b *Bot) toggleNotify(svc string) error {
	if !contains(b.order, svc) {
		return fmt.Errorf("servicio desconocido")
	}
	b.smu.Lock()
	b.notify.set(svc, !b.notify.on(svc))
	b.smu.Unlock()
	if err := b.saveState(false); err != nil {
		log.Printf("telegram: no se pudo guardar el aviso: %v", err)
		return err
	}
	return nil
}

func onOff(v bool) string {
	if v {
		return "sí"
	}
	return "no"
}

// sysText: recursos del servidor para /recursos y el botón del menú.
func (b *Bot) sysText() string {
	if b.sys == nil {
		return "🖥 Recursos del servidor no disponibles."
	}
	s, ok := b.sys.Latest()
	if !ok {
		s = b.sys.Sample()
	}
	return formatSys(s)
}

// ---- Avisos de caída y recuperación de un servicio ----

// downAfter: lecturas seguidas fallidas para dar un servicio por caído (evita avisar por un fallo suelto).
const downAfter = 3

type healthState struct {
	fails int
	first time.Time // primer fallo de la racha
	down  bool      // ya se avisó de la caída
}

// configErr: errores de configuración (no son una caída) que no deben avisar.
func configErr(msg string) bool { return strings.HasPrefix(msg, "sin credenciales") }

// observeHealth avisa cuando Plex o Navidrome dejan de responder (tras downAfter fallos seguidos) y cuando vuelven.
func (b *Bot) observeHealth(sn Snapshot) {
	if sn.Svc == "" {
		return
	}
	now := time.Now()
	b.nmu.Lock()
	if b.health == nil {
		b.health = map[string]*healthState{}
	}
	h := b.health[sn.Svc]
	if h == nil {
		h = &healthState{}
		b.health[sn.Svc] = h
	}
	var msg string
	switch {
	case sn.Online:
		if h.down {
			msg = fmt.Sprintf("🟢 <b>%s</b> vuelve a responder (estuvo caído %s).", html.EscapeString(svcLabel[sn.Svc]), fmtSpan(now.Sub(h.first)))
		}
		*h = healthState{}
	case configErr(sn.Err):
		*h = healthState{}
	default:
		if h.fails == 0 {
			h.first = now
		}
		h.fails++
		if h.fails == downAfter && !h.down {
			h.down = true
			msg = fmt.Sprintf("🔴 <b>%s</b> no responde: %s", html.EscapeString(svcLabel[sn.Svc]), html.EscapeString(firstNonEmpty(sn.Err, "sin conexión")))
		}
	}
	b.nmu.Unlock()
	if msg != "" {
		go b.broadcast(func(chat int64) error { return b.sendText(chat, msg) })
	}
}
