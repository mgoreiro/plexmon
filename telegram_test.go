// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeTG struct {
	mu       sync.Mutex
	texts    []string
	photos   [][]byte
	docs     map[string]string // nombre → contenido de los documentos enviados
	markups  []string
	answers  []string
	commands string
	srv      *httptest.Server
}

func newFakeTG(t *testing.T) *fakeTG {
	f := &fakeTG{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !strings.HasPrefix(r.URL.Path, "/bot1:TOKEN123/") {
			fmt.Fprint(w, `{"ok":false,"description":"Unauthorized"}`)
			return
		}
		switch strings.TrimPrefix(r.URL.Path, "/bot1:TOKEN123/") {
		case "sendMessage":
			r.ParseForm()
			f.texts = append(f.texts, r.PostForm.Get("chat_id")+"|"+r.PostForm.Get("text"))
			f.markups = append(f.markups, r.PostForm.Get("reply_markup"))
		case "sendPhoto":
			r.ParseMultipartForm(8 << 20)
			fh, _, err := r.FormFile("photo")
			if err == nil {
				b, _ := io.ReadAll(fh)
				f.photos = append(f.photos, b)
			}
		case "sendDocument":
			r.ParseMultipartForm(8 << 20)
			if fh, hd, err := r.FormFile("document"); err == nil {
				b, _ := io.ReadAll(fh)
				if f.docs == nil {
					f.docs = map[string]string{}
				}
				f.docs[hd.Filename] = string(b)
			}
		case "editMessageText":
			r.ParseForm()
			f.texts = append(f.texts, r.PostForm.Get("chat_id")+"|EDIT|"+r.PostForm.Get("text"))
			f.markups = append(f.markups, r.PostForm.Get("reply_markup"))
		case "answerCallbackQuery":
			r.ParseForm()
			f.answers = append(f.answers, r.PostForm.Get("callback_query_id")+"|"+r.PostForm.Get("text"))
		case "setMyCommands":
			r.ParseForm()
			f.commands = r.PostForm.Get("commands")
		case "getMe":
			fmt.Fprint(w, `{"ok":true,"result":{"username":"plexmon_bot"}}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTG) all() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.texts, "\n---\n")
}

func testBot(t *testing.T, f *fakeTG) (*Bot, *Store) {
	dir := t.TempDir()
	store := NewStore(dir, []string{"plex", "navidrome"})
	rec, _ := NewRecorder(dir, 30)
	// 3 horas de datos sintéticos: Plex 1 MB/s LAN + 0,5 MB/s WAN; Navidrome 100 KB/s LAN
	now := time.Now()
	for _, sv := range []string{"plex", "navidrome"} {
		for i := 180; i > 0; i-- {
			ts := now.Add(-time.Duration(i) * time.Minute)
			tr := store.trs[sv]
			lan, wan := 60e6, 30e6
			if sv == "navidrome" {
				lan, wan = 6e6, 0
			}
			tr.addMinuteForTest(ts, lan, wan)
		}
		rec.Record(sv, store.trs[sv], 1, true)
	}
	store.Ingest(Snapshot{Svc: "plex", Online: true, Version: "1.40", Sessions: []Session{{User: "ana", Title: "Dune <2>", Player: "TV", State: "playing", Mode: "directo", Kbps: 8000}}}, nil)
	b, err := NewBot(TelegramCfg{Token: "1:TOKEN123", ChatIDs: []int64{42}, Reports: []ReportSpec{{Schedule: "08:00", Charts: true}}}, store, []string{"plex", "navidrome"})
	if err != nil {
		t.Fatal(err)
	}
	b.api = f.srv.URL
	return b, store
}

func TestParseWindowAndSchedule(t *testing.T) {
	now := time.Date(2026, 3, 4, 15, 0, 0, 0, time.Local)
	for in, want := range map[string]time.Duration{"90m": 90 * time.Minute, "24h": 24 * time.Hour, "7d": 168 * time.Hour, "1w": 168 * time.Hour,
		"semana": 168 * time.Hour, "hoy": 15 * time.Hour} {
		if d, err := parseWindow(in, now); err != nil || d != want {
			t.Errorf("%q -> %v %v, quería %v", in, d, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "0h", "999d", "-1h", "10x"} {
		if _, err := parseWindow(bad, now); err == nil {
			t.Errorf("%q debería fallar", bad)
		}
	}
	d, _ := parseSchedule(ReportSpec{Schedule: "08:00"})
	n := d.next(now)
	if n.Day() != 5 || n.Hour() != 8 || d.window != 24*time.Hour {
		t.Errorf("diario: %v %v", n, d.window)
	}
	n = d.next(time.Date(2026, 3, 4, 7, 0, 0, 0, time.Local))
	if n.Day() != 4 || n.Hour() != 8 {
		t.Errorf("diario antes de la hora: %v", n)
	}
	w, err := parseSchedule(ReportSpec{Schedule: "lun 09:30", Window: "3d"})
	if err != nil || w.window != 72*time.Hour {
		t.Fatalf("semanal: %v %+v", err, w)
	}
	if n := w.next(now); n.Weekday() != time.Monday || n.Hour() != 9 || n.Minute() != 30 || !n.After(now) {
		t.Errorf("semanal: %v", n)
	}
	e, err := parseSchedule(ReportSpec{Schedule: "every 6h"})
	if err != nil || e.next(now) != now.Add(6*time.Hour) || e.window != 6*time.Hour {
		t.Errorf("intervalo: %v %+v", err, e)
	}
	for _, bad := range []string{"", "25:00", "mon", "every 1m", "funes 09:00", "08:60", "foo bar baz"} {
		if _, err := parseSchedule(ReportSpec{Schedule: bad}); err == nil {
			t.Errorf("%q debería ser inválido", bad)
		}
	}
	if _, err := parseSchedule(ReportSpec{Schedule: "08:00", Window: "x"}); err == nil {
		t.Error("ventana inválida debería fallar")
	}
}

func TestBotCommands(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	now := time.Now()

	b.Handle(42, "/resumen 3h", now)
	out := f.all()
	for _, w := range range3("Resumen de tráfico", "Plex", "Navidrome", "LAN", "WAN", "Total") {
		if !strings.Contains(out, w) {
			t.Errorf("/resumen: falta %q en\n%s", w, out)
		}
	}
	b.Handle(42, "/ahora", now)
	out = f.all()
	if !strings.Contains(out, "Tráfico en curso") || !strings.Contains(out, "ana") || !strings.Contains(out, "Dune &lt;2&gt;") {
		t.Errorf("/ahora (debe escapar HTML):\n%s", out)
	}
	b.Handle(42, "/grafica plex 2h", now)
	if len(f.photos) != 1 {
		t.Fatalf("esperaba 1 gráfica, hay %d", len(f.photos))
	}
	img, err := png.Decode(bytes.NewReader(f.photos[0]))
	if err != nil || img.Bounds().Dx() != 960 {
		t.Errorf("PNG inválido: %v", err)
	}
	b.Handle(42, "/grafica", now) // todos los servicios
	if len(f.photos) != 3 {
		t.Errorf("sin servicio: esperaba 3 gráficas en total, hay %d", len(f.photos))
	}
	b.Handle(42, "/grafica@plexmon_bot navidrome 1h", now)
	if len(f.photos) != 4 {
		t.Errorf("con @bot: %d", len(f.photos))
	}
	n := len(f.texts)
	b.Handle(42, "/resumen zzz", now)
	if !strings.Contains(f.all(), "período no válido") || len(f.texts) != n+1 {
		t.Error("período inválido debe responder con error")
	}
	b.Handle(42, "/ayuda", now)
	b.Handle(42, "/loquesea", now)
	b.Handle(42, "hola", now) // texto sin comando: se ignora
	if !strings.Contains(f.all(), "/resumen [período]") || !strings.Contains(f.all(), "no reconocido") {
		t.Error("ayuda o comando desconocido")
	}
}

func range3(s ...string) []string { return s }

func TestBotAuthorization(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	now := time.Now()
	b.Handle(666, "/resumen", now)
	out := f.all()
	if !strings.Contains(out, "no autorizado") && !strings.Contains(out, "no autorizado") && !strings.Contains(strings.ToLower(out), "no autorizado") {
		t.Fatalf("debe rechazar: %s", out)
	}
	if strings.Contains(out, "Resumen de tráfico") || len(f.photos) != 0 {
		t.Error("¡filtró datos a un chat no autorizado!")
	}
	if !strings.Contains(out, "666") {
		t.Error("debe indicar el id para poder autorizarlo")
	}
	n := len(f.texts)
	b.Handle(666, "/ahora", now.Add(time.Second)) // limitado: no responde en bucle
	b.Handle(666, "/grafica", now.Add(2*time.Second))
	if len(f.texts) != n || len(f.photos) != 0 {
		t.Error("los chats no autorizados no deben recibir más respuestas durante 1 min")
	}
	b.Handle(42, "/id", now)
	if !strings.Contains(f.all(), "<code>42</code>") {
		t.Error("/id")
	}
}

func TestBotScheduledReport(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.runReport(b.sched[0], time.Now())
	if !strings.Contains(f.all(), "42|📊") || len(f.photos) != 2 {
		t.Errorf("informe programado: textos=%q fotos=%d", f.all(), len(f.photos))
	}
}

func TestBotTokenNeverLeaks(t *testing.T) {
	b, _ := NewBot(TelegramCfg{Token: "SECRETTOKEN"}, NewStore(t.TempDir(), []string{"plex"}), []string{"plex"})
	b.api = "http://127.0.0.1:1" // nada escucha: el error de red incluye la URL
	err := b.sendText(1, "x")
	if err == nil || strings.Contains(err.Error(), "SECRETTOKEN") {
		t.Errorf("el token no debe aparecer en los errores: %v", err)
	}
	if _, err := NewBot(TelegramCfg{Token: ""}, nil, nil); err == nil {
		t.Error("sin token debe fallar")
	}
	if _, err := NewBot(TelegramCfg{Token: "x", Reports: []ReportSpec{{Schedule: "nunca"}}}, nil, nil); err == nil {
		t.Error("informe inválido debe fallar")
	}
}

func TestSplitMsg(t *testing.T) {
	s := strings.Repeat("linea de texto\n", 600)
	parts := splitMsg(s, 4000)
	if len(parts) < 2 {
		t.Fatal("debe partir")
	}
	for _, p := range parts {
		if len(p) > 4000 {
			t.Error("parte demasiado larga")
		}
	}
}

// addMinuteForTest reparte lan/wan bytes de un minuto de forma uniforme en sus 60 segundos.
func (t *Traffic) addMinuteForTest(ts time.Time, lan, wan float64) {
	start := ts.Unix() / 60 * 60
	for s := int64(0); s < 60; s++ {
		t.set(start+s, lan/60, wan/60)
	}
}
