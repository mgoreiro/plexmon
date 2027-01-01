// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TelegramCfg es el bloque "telegram" de plexmon.json (solo lo usa el daemon).
type TelegramCfg struct {
	Token   string       `json:"token"`
	ChatIDs []int64      `json:"chat_ids"`
	Reports []ReportSpec `json:"reports"`
	Notify  NotifyCfg    `json:"notify"`
	Alerts  AlertsCfg    `json:"alerts"`
}

var connectRetry = 15 * time.Second

var telegramAPI = "https://api.telegram.org" // sustituible en los tests

// Bot atiende los comandos de Telegram y envía los informes programados.
type Bot struct {
	token   string
	api     string // https://api.telegram.org (sustituible en los tests)
	chats   map[int64]bool
	store   *Store
	order   []string
	sched   []schedule
	hc      *http.Client
	lastErr string
	mu      sync.Mutex
	unauthd map[int64]time.Time
	online  bool
	user    string
	netErr  string

	smu         sync.Mutex // protege reports, sched y paused
	reports     []ReportSpec
	paused      bool
	notify      NotifyCfg // avisos de inicio de reproducción (protegido por smu)
	fileNotify  NotifyCfg // los de plexmon.json
	nmu         sync.Mutex
	seen        map[string]map[string]bool // reproducciones vistas por servicio (protegido por nmu)
	health      map[string]*healthState    // estado de cada servicio para los avisos de caída (protegido por nmu)
	alerts      AlertsCfg
	diskHigh    map[string]bool // volúmenes ya avisados como llenos (nmu)
	wanAt       time.Time       // última comprobación de WAN (nmu)
	wanHits     int
	wanHigh     bool
	histBad     bool         // ya se avisó de un fallo del historial (nmu)
	notified    string       // última versión nueva de la que se avisó (smu)
	fileReports []ReportSpec // programación de plexmon.json (a la que vuelve «Restablecer»)
	override    bool         // la programación viene de bot-state.json y no de plexmon.json
	reload      chan struct{}
	stateDir    string
	meta        BotMeta
	sys         *SysMonitor // recursos del servidor (lo asigna el daemon)
	drafts      map[int64]*draft
}

// Status resume el estado del bot para daemon.json.
func (b *Bot) Status() string {
	b.mu.Lock()
	online, user, netErr := b.online, b.user, b.netErr
	b.mu.Unlock()
	if !online {
		return "sin conexión con Telegram: " + netErr
	}
	b.smu.Lock()
	n := len(b.sched)
	b.smu.Unlock()
	who := "activo"
	if user != "" {
		who += " @" + user
	}
	return fmt.Sprintf("%s, %d chat(s), %d informe(s)", who, len(b.chats), n)
}

// setNet registra el resultado de la última comunicación con Telegram.
func (b *Bot) setNet(err error) {
	b.mu.Lock()
	b.online, b.netErr = err == nil, ""
	if err != nil {
		b.netErr = err.Error()
	}
	b.mu.Unlock()
}

// netHint orienta sobre el motivo más habitual de un fallo de red.
func netHint(err error) string {
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "no such host") || strings.Contains(s, "lookup"):
		return " (¿DNS? el equipo no resuelve api.telegram.org)"
	case strings.Contains(s, "timeout") || strings.Contains(s, "deadline"):
		return " (¿cortafuegos o red bloqueando api.telegram.org:443?)"
	case strings.Contains(s, "refused") || strings.Contains(s, "reset"):
		return " (conexión rechazada: ¿cortafuegos, proxy o bloqueo del operador?)"
	case strings.Contains(s, "certificate") || strings.Contains(s, "x509"):
		return " (error de certificado: ¿reloj del equipo o proxy que intercepta TLS?)"
	}
	return ""
}

// connect valida el bot y registra los comandos del menú; reintenta hasta lograrlo (la red puede no estar
// lista cuando el servicio arranca con el equipo).
func (b *Bot) connect(stop <-chan struct{}) {
	for {
		var me struct {
			Username string `json:"username"`
		}
		err := b.call("getMe", url.Values{}, &me)
		b.setNet(err)
		if err == nil {
			b.mu.Lock()
			b.user = me.Username
			b.mu.Unlock()
			log.Printf("telegram: bot @%s activo, %d chat(s) autorizado(s), %d informe(s) programado(s)", me.Username, len(b.chats), len(b.sched))
			if err := b.registerCommands(); err != nil {
				log.Printf("telegram: no se pudieron registrar los comandos del menú: %v", err)
			} else {
				log.Printf("telegram: comandos del menú registrados")
			}
			return
		}
		b.logErr("sin conexión con Telegram: %v%s", err, netHint(err))
		select {
		case <-stop:
			return
		case <-time.After(connectRetry):
		}
	}
}

func NewBot(tc TelegramCfg, store *Store, order []string) (*Bot, error) {
	if strings.TrimSpace(tc.Token) == "" {
		return nil, fmt.Errorf("falta el token del bot")
	}
	b := &Bot{token: strings.TrimSpace(tc.Token), api: telegramAPI, chats: map[int64]bool{},
		store: store, order: order, hc: &http.Client{Timeout: 45 * time.Second}, unauthd: map[int64]time.Time{}, reload: make(chan struct{}, 1), drafts: map[int64]*draft{}}
	b.notify, b.fileNotify, b.alerts = tc.Notify, tc.Notify, tc.Alerts
	for _, id := range tc.ChatIDs {
		b.chats[id] = true
	}
	for _, r := range tc.Reports {
		sc, err := parseSchedule(r)
		if err != nil {
			return nil, err
		}
		b.sched = append(b.sched, sc)
		b.reports = append(b.reports, r)
		b.fileReports = append(b.fileReports, r)
	}
	return b, nil
}

// clean evita que el token aparezca en errores (la URL de la API lo contiene).
func (b *Bot) clean(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), b.token, "<token>"))
}

func (b *Bot) call(method string, params url.Values, out any) error {
	return b.do(method, "application/x-www-form-urlencoded", strings.NewReader(params.Encode()), out)
}

func (b *Bot) do(method, ctype string, body io.Reader, out any) error {
	b.mu.Lock()
	api := b.api
	b.mu.Unlock()
	req, err := http.NewRequest("POST", api+"/bot"+b.token+"/"+method, body)
	if err != nil {
		return b.clean(err)
	}
	req.Header.Set("Content-Type", ctype)
	resp, err := b.hc.Do(req)
	if err != nil {
		return b.clean(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("telegram %s: HTTP %d", method, resp.StatusCode)
	}
	if !env.OK {
		return fmt.Errorf("telegram %s: %s (HTTP %d)", method, env.Description, resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (b *Bot) sendText(chat int64, text string) error {
	for _, part := range splitMsg(text, 4000) {
		if err := b.call("sendMessage", url.Values{"chat_id": {strconv.FormatInt(chat, 10)},
			"text": {part}, "parse_mode": {"HTML"}, "disable_web_page_preview": {"true"}}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bot) sendPhoto(chat int64, png []byte, caption string) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("chat_id", strconv.FormatInt(chat, 10))
	_ = w.WriteField("caption", caption)
	fw, _ := w.CreateFormFile("photo", "grafica.png")
	_, _ = fw.Write(png)
	_ = w.Close()
	return b.do("sendPhoto", w.FormDataContentType(), &buf, nil)
}

// splitMsg parte el texto por líneas para respetar el límite de Telegram.
func splitMsg(s string, max int) []string {
	var out []string
	for len(s) > max {
		cut := strings.LastIndex(s[:max], "\n")
		if cut <= 0 {
			cut = max
		}
		out = append(out, s[:cut])
		s = strings.TrimLeft(s[cut:], "\n")
	}
	return append(out, s)
}

func (b *Bot) broadcast(f func(chat int64) error) {
	for id := range b.chats {
		if err := f(id); err != nil {
			b.logErr("envío a %d: %v", id, err)
		}
	}
}

// logErr registra el error solo cuando cambia, para no inundar el log si Telegram no responde.
func (b *Bot) logErr(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	b.mu.Lock()
	same := msg == b.lastErr
	b.lastErr = msg
	b.mu.Unlock()
	if !same {
		log.Printf("telegram: %s", msg)
	}
}

// ---- Contenido ----

func (b *Bot) summaryText(window time.Duration, now time.Time) string {
	from := now.Add(-window)
	var sums []Summary
	for _, sv := range b.order {
		sums = append(sums, b.store.Summary(sv, from, now))
	}
	return formatSummary(sums, from, now)
}

func (b *Bot) charts(chat int64, svcs []string, window time.Duration, now time.Time) {
	from := now.Add(-window)
	n := 120
	if secs := int(window.Seconds()); secs < n {
		n = secs
	}
	for _, sv := range svcs {
		lan, wan := b.store.Series([]string{sv}, n, window, now)
		sum := b.store.Summary(sv, from, now)
		cap := fmt.Sprintf("%s · últimas %s · %s", svcLabel[sv], describeWindow(window), fmtBytes(sum.Lan+sum.Wan))
		img, err := renderChart(svcLabel[sv]+" — tráfico", cap, lan, wan, from, now)
		if err != nil {
			_ = b.sendText(chat, "No hay datos para "+svcLabel[sv])
			continue
		}
		if err := b.sendPhoto(chat, img, cap); err != nil {
			b.logErr("envío de gráfica: %v", err)
		}
	}
}

// ---- Comandos ----

// Handle procesa un mensaje entrante. Devuelve false si el chat no está autorizado.
func (b *Bot) Handle(chat int64, text string, now time.Time) {
	f := strings.Fields(text)
	if len(f) == 0 {
		return
	}
	if !strings.HasPrefix(f[0], "/") {
		if b.chats[chat] {
			b.draftText(chat, text) // texto libre dentro del asistente de programación
		}
		return
	}
	cmd := strings.ToLower(strings.SplitN(strings.TrimPrefix(f[0], "/"), "@", 2)[0])
	args := f[1:]
	if cmd == "id" || !b.chats[chat] {
		b.mu.Lock()
		last, seen := b.unauthd[chat]
		throttle := !b.chats[chat] && seen && now.Sub(last) < time.Minute
		if !b.chats[chat] {
			b.unauthd[chat] = now
		}
		b.mu.Unlock()
		if throttle {
			return
		}
		msg := fmt.Sprintf("Id de este chat: <code>%d</code>", chat)
		if !b.chats[chat] {
			msg = "⛔ Chat no autorizado. " + msg + "\nPara autorizarlo añádalo a <code>chat_ids</code> en la sección telegram de plexmon.json y reinicie el daemon."
			log.Printf("telegram: comando %q de un chat no autorizado (%d)", cmd, chat)
		}
		if err := b.sendText(chat, msg); err != nil {
			b.logErr("respuesta: %v", err)
		}
		return
	}
	reply := func(s string) {
		if err := b.sendText(chat, s); err != nil {
			b.logErr("respuesta: %v", err)
		}
	}
	window := func(i int, def time.Duration) (time.Duration, bool) {
		if i >= len(args) {
			return def, true
		}
		d, err := parseWindow(args[i], now)
		if err != nil {
			reply("⚠️ " + err.Error())
			return 0, false
		}
		return d, true
	}
	delete(b.drafts, chat)
	switch cmd {
	case "start", "menu":
		if err := b.sendKB(chat, mainText, b.mainKB()); err != nil {
			b.logErr("respuesta: %v", err)
		}
	case "ayuda", "help":
		reply(botHelp)
	case "resumen", "summary":
		if w, ok := window(0, 24*time.Hour); ok {
			reply(b.summaryText(w, now))
		}
	case "recursos", "sistema", "resources":
		reply(b.sysText())
		if len(args) > 0 {
			if w, ok := window(0, 0); ok {
				b.resChart(chat, w, now)
			}
		}
	case "exportar", "export":
		if w, ok := window(0, 24*time.Hour); ok {
			b.exportTo(chat, w, now)
		}
	case "ahora", "now", "estado":
		snaps, cur := b.store.Live()
		reply(formatNow(b.order, snaps, cur))
	case "grafica", "gráfica", "chart":
		svcs := b.order
		wi := 0
		if len(args) > 0 {
			if sv := svcFromName(args[0]); sv != "" {
				svcs, wi = []string{sv}, 1
			} else if args[0] == "todos" || args[0] == "all" {
				wi = 1
			}
		}
		if len(svcs) == 1 && !contains(b.order, svcs[0]) {
			reply("⚠️ Ese servicio no está monitorizado en este daemon")
			return
		}
		if w, ok := window(wi, 6*time.Hour); ok {
			b.charts(chat, svcs, w, now)
		}
	default:
		reply("Comando no reconocido. /ayuda")
	}
}

func svcFromName(s string) string {
	switch strings.ToLower(s) {
	case "plex":
		return "plex"
	case "navidrome", "navi", "nd":
		return "navidrome"
	}
	return ""
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ---- Bucles ----

type tgUpdate struct {
	UpdateID int `json:"update_id"`
	Message  *struct {
		Date int64  `json:"date"`
		Text string `json:"text"`
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
	} `json:"message"`
	Callback *struct {
		ID      string `json:"id"`
		Data    string `json:"data"`
		Message *struct {
			MessageID int64 `json:"message_id"`
			Chat      struct {
				ID int64 `json:"id"`
			} `json:"chat"`
		} `json:"message"`
	} `json:"callback_query"`
}

// Run arranca el sondeo de comandos y el planificador; vuelve cuando se cierra stop.
func (b *Bot) Run(stop <-chan struct{}) {
	go b.connect(stop)
	go b.updateLoop(stop)
	if len(b.chats) == 0 {
		log.Printf("AVISO: telegram sin chat_ids: el bot solo responderá a /id; añada su id a plexmon.json")
	}
	done := make(chan struct{})
	go func() { b.schedule(stop); close(done) }()
	b.poll(stop)
	<-done
}

func (b *Bot) poll(stop <-chan struct{}) {
	offset := 0
	started := time.Now()
	for {
		select {
		case <-stop:
			return
		default:
		}
		var ups []tgUpdate
		err := b.call("getUpdates", url.Values{"offset": {strconv.Itoa(offset)}, "timeout": {"25"},
			"allowed_updates": {`["message","callback_query"]`}}, &ups)
		b.setNet(err)
		if err != nil {
			b.logErr("getUpdates: %v%s", err, netHint(err))
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Second):
			}
			continue
		}
		b.mu.Lock()
		b.lastErr = ""
		b.mu.Unlock()
		for _, u := range ups {
			offset = u.UpdateID + 1
			if cb := u.Callback; cb != nil && cb.Message != nil {
				b.HandleCallback(cb.Message.Chat.ID, cb.Message.MessageID, cb.ID, cb.Data, time.Now())
				continue
			}
			if u.Message == nil || time.Unix(u.Message.Date, 0).Before(started.Add(-5*time.Minute)) {
				continue // órdenes viejas acumuladas mientras el daemon estaba parado
			}
			b.Handle(u.Message.Chat.ID, u.Message.Text, time.Now())
		}
	}
}

func (b *Bot) runReport(s schedule, now time.Time) {
	text := b.summaryText(s.window, now)
	b.broadcast(func(chat int64) error {
		if err := b.sendText(chat, text); err != nil {
			return err
		}
		if s.charts {
			b.charts(chat, b.order, s.window, now)
		}
		return nil
	})
	log.Printf("telegram: informe %q enviado a %d chat(s)", s.label, len(b.chats))
}
