// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lastMarkup(f *fakeTG) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.markups) == 0 {
		return ""
	}
	return f.markups[len(f.markups)-1]
}

func lastText(f *fakeTG) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.texts[len(f.texts)-1]
}

func click(b *Bot, data string) { b.HandleCallback(42, 100, "cb1", data, time.Now()) }

func TestBotMenuNavigation(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.meta = BotMeta{Version: "9.9", Interval: 2 * time.Second, Retention: 365, DataDir: "/var/lib/plexmon", ConfigFile: "/etc/plexmon/plexmon.json",
		NaviURL: safeURL("http://u:SECRETO@nas:4533/?p=1"), Started: time.Now().Add(-2 * time.Hour)}
	b.Handle(42, "/menu", time.Now())
	if !strings.Contains(lastText(f), "Plex Monitor") || !strings.Contains(lastMarkup(f), "callback_data") {
		t.Fatalf("/menu: %q %q", lastText(f), lastMarkup(f))
	}
	var mk struct {
		K [][]struct{ Text, Callback_data string } `json:"inline_keyboard"`
	}
	if err := json.Unmarshal([]byte(lastMarkup(f)), &mk); err != nil || len(mk.K) != 3 {
		t.Fatalf("teclado: %v %s", err, lastMarkup(f))
	}
	for _, row := range mk.K {
		for _, bt := range row {
			if len(bt.Callback_data) > 64 {
				t.Errorf("callback_data demasiado largo: %q", bt.Callback_data)
			}
		}
	}
	click(b, "r")
	if !strings.Contains(lastText(f), "EDIT|") || !strings.Contains(lastMarkup(f), "r:24h") {
		t.Errorf("selector de período: %q", lastText(f))
	}
	click(b, "r:7d")
	if !strings.Contains(lastText(f), "Resumen de tráfico") || !strings.Contains(lastText(f), "7 d") {
		t.Errorf("resumen: %q", lastText(f))
	}
	click(b, "n")
	if !strings.Contains(lastText(f), "Tráfico en curso") {
		t.Errorf("ahora: %q", lastText(f))
	}
	click(b, "g")
	click(b, "g:plex")
	click(b, "g:plex:6h")
	if len(f.photos) != 1 || !strings.Contains(lastText(f), "¿Algo más?") {
		t.Errorf("gráfica: fotos=%d", len(f.photos))
	}
	click(b, "g:all:1h")
	if len(f.photos) != 3 {
		t.Errorf("todos: fotos=%d", len(f.photos))
	}
	click(b, "g:nada:1h") // servicio inexistente: se ignora
	if len(f.photos) != 3 {
		t.Error("servicio inválido no debe generar gráficas")
	}
	click(b, "c")
	cfg := lastText(f)
	for _, w := range []string{"Configuración", "9.9", "Plex, Navidrome", "http://nas:4533", "/var/lib/plexmon", "Chats autorizados: 1", "Informes: 1", "Diario 08:00"} {
		if !strings.Contains(cfg, w) {
			t.Errorf("config: falta %q en\n%s", w, cfg)
		}
	}
	for _, leak := range []string{"SECRETO", "1:TOKEN123", "TOKEN123", "p=1"} {
		if strings.Contains(cfg, leak) {
			t.Errorf("la configuración filtra %q", leak)
		}
	}
	click(b, "h")
	if !strings.Contains(lastText(f), "/menu") {
		t.Error("la ayuda debe mencionar /menu")
	}
}

func TestBotMenuUnauthorized(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.HandleCallback(666, 1, "cbX", "c", time.Now())
	b.HandleCallback(666, 1, "cbX", "s:d:0", time.Now())
	if len(f.texts) != 0 || len(f.photos) != 0 {
		t.Errorf("un chat no autorizado no debe recibir nada: %v", f.texts)
	}
	if len(b.reports) != 1 {
		t.Error("un chat no autorizado no puede cambiar la programación")
	}
	if !strings.Contains(strings.Join(f.answers, "\n"), "no autorizado") {
		t.Errorf("respuesta al botón: %v", f.answers)
	}
	b.Handle(666, "08:00", time.Now()) // texto suelto: ignorado
	if len(f.texts) != 0 {
		t.Error("texto de un chat no autorizado")
	}
}

func TestBotScheduleWizardAndPersistence(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	state := t.TempDir()
	b.LoadState(state)
	click(b, "s")
	if !strings.Contains(lastText(f), "Programación de informes") || !strings.Contains(lastText(f), "Diario 08:00") || !strings.Contains(lastText(f), "plexmon.json") {
		t.Fatalf("lista: %q", lastText(f))
	}
	// diario 21:30 con ventana 12h... por texto, con gráficas
	click(b, "s:a")
	click(b, "a:t:d")
	b.Handle(42, "25:00", time.Now())
	if !strings.Contains(lastText(f), "fuera de rango") {
		t.Errorf("hora inválida: %q", lastText(f))
	}
	b.Handle(42, "21:30", time.Now())
	b.Handle(42, "zzz", time.Now())
	if !strings.Contains(lastText(f), "período no válido") {
		t.Errorf("período inválido: %q", lastText(f))
	}
	b.Handle(42, "12h", time.Now())
	if !strings.Contains(lastText(f), "gráfica") {
		t.Errorf("pregunta por gráficas: %q", lastText(f))
	}
	click(b, "a:c:1")
	if !strings.Contains(lastText(f), "Confirmar") || !strings.Contains(lastText(f), "21:30") {
		t.Fatalf("confirmación: %q", lastText(f))
	}
	click(b, "a:ok")
	if len(b.reports) != 2 || b.reports[1].Schedule != "21:30" || b.reports[1].Window != "12h" || !b.reports[1].Charts || len(b.sched) != 2 {
		t.Fatalf("no se añadió: %+v", b.reports)
	}
	select {
	case <-b.reload:
	default:
		t.Error("debe avisar al planificador")
	}
	if !strings.Contains(lastText(f), "Informe guardado") || !strings.Contains(lastText(f), "editada desde Telegram") {
		t.Errorf("tras guardar: %q", lastText(f))
	}
	// semanal: miércoles 09:00, ventana = frecuencia
	click(b, "s:a")
	click(b, "a:t:w")
	click(b, "a:w:3")
	click(b, "a:h:09:00")
	click(b, "a:v:auto")
	click(b, "a:c:0")
	click(b, "a:ok")
	if len(b.reports) != 3 || b.reports[2].Schedule != "mie 09:00" || b.reports[2].Window != "" || b.sched[2].weekday != time.Wednesday {
		t.Fatalf("semanal: %+v", b.reports)
	}
	// cada N horas por texto
	click(b, "s:a")
	click(b, "a:t:e")
	b.Handle(42, "1m", time.Now())
	if !strings.Contains(lastText(f), "mínimo 5m") {
		t.Errorf("intervalo corto: %q", lastText(f))
	}
	b.Handle(42, "90m", time.Now())
	click(b, "a:v:6h")
	click(b, "a:c:0")
	click(b, "a:ok")
	if len(b.reports) != 4 || b.reports[3].Schedule != "every 90m" || b.sched[3].every != 90*time.Minute {
		t.Fatalf("cada N: %+v", b.reports)
	}
	// persistencia: un bot nuevo recupera la programación editada
	b2, _ := testBot(t, f)
	b2.LoadState(state)
	if len(b2.reports) != 4 || !b2.override || b2.reports[1].Schedule != "21:30" {
		t.Errorf("recarga: %+v override=%v", b2.reports, b2.override)
	}
	raw, _ := os.ReadFile(filepath.Join(state, botStateFile))
	if strings.Contains(string(raw), "TOKEN") {
		t.Error("el fichero de estado no debe contener el token")
	}
	// borrar el informe 2 (índice 1)
	click(b, "s:d:1")
	if len(b.reports) != 3 || b.reports[1].Schedule == "21:30" {
		t.Errorf("borrado: %+v", b.reports)
	}
	// pausar y reanudar
	click(b, "s:p")
	if !b.paused || !strings.Contains(lastText(f), "Pausados") {
		t.Errorf("pausa: %q", lastText(f))
	}
	b3, _ := testBot(t, f)
	b3.LoadState(state)
	if !b3.paused || len(b3.reports) != 3 {
		t.Error("la pausa y el borrado deben persistir")
	}
	click(b, "s:p")
	if b.paused {
		t.Error("reanudar")
	}
	// enviar un informe ahora
	n := len(f.photos)
	click(b, "s:t:0")
	if !strings.Contains(f.all(), "Resumen de tráfico") || len(f.photos) != n+2 {
		t.Errorf("enviar ahora (el 1.º lleva gráficas): fotos %d→%d", n, len(f.photos))
	}
	// restablecer a plexmon.json
	click(b, "s:r")
	if len(b.reports) != 1 || b.reports[0].Schedule != "08:00" || b.override {
		t.Errorf("restablecer: %+v", b.reports)
	}
	if _, err := os.Stat(filepath.Join(state, botStateFile)); err == nil {
		t.Error("restablecer debe borrar el fichero de estado")
	}
	// cancelar el asistente y que el texto suelto no haga nada
	click(b, "s:a")
	click(b, "a:x")
	n2 := len(f.texts)
	b.Handle(42, "10:00", time.Now())
	if len(f.texts) != n2 {
		t.Error("sin asistente activo el texto suelto se ignora")
	}
	// límite de informes
	many := make([]ReportSpec, maxReports+1)
	for i := range many {
		many[i] = ReportSpec{Schedule: "08:00"}
	}
	if err := b.applyReports(many, false); err == nil {
		t.Error("debe limitar el número de informes")
	}
	if err := b.applyReports([]ReportSpec{{Schedule: "mal"}}, false); err == nil {
		t.Error("debe validar los horarios")
	}
	if len(b.reports) != 1 {
		t.Error("un cambio inválido no debe aplicarse")
	}
}

func TestBotSchedulerReload(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { b.schedule(stop); close(done) }()
	time.Sleep(100 * time.Millisecond)
	b.applyReports([]ReportSpec{{Schedule: "every 5m"}}, false)
	b.setPaused(true)
	time.Sleep(100 * time.Millisecond)
	close(stop)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("el planificador no termina al pedirlo")
	}
	if len(f.texts) != 0 {
		t.Error("no debe enviar nada si no ha llegado la hora")
	}
}

func TestBotCommandsRegistered(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.registerCommands()
	if !strings.Contains(f.commands, `"command":"menu"`) || !strings.Contains(f.commands, "grafica") {
		t.Errorf("setMyCommands: %s", f.commands)
	}
}

func TestBotConnectRetriesAndRegistersCommands(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	old := connectRetry
	connectRetry = 30 * time.Millisecond
	defer func() { connectRetry = old }()
	// primero apunta a un puerto cerrado: sin conexión
	good := b.api
	b.api = "http://127.0.0.1:1"
	stop := make(chan struct{})
	defer close(stop)
	go b.connect(stop)
	time.Sleep(150 * time.Millisecond)
	st := b.Status()
	if !strings.HasPrefix(st, "sin conexión con Telegram:") || strings.Contains(st, "TOKEN123") {
		t.Errorf("estado sin red: %q", st)
	}
	// vuelve la red: se conecta solo, registra los comandos y el estado se corrige
	b.mu.Lock()
	b.api = good
	b.mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !strings.HasPrefix(b.Status(), "activo") {
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.HasPrefix(b.Status(), "activo @plexmon_bot, 1 chat(s), 1 informe(s)") {
		t.Errorf("estado tras recuperar la red: %q", b.Status())
	}
	f.mu.Lock()
	cmds := f.commands
	f.mu.Unlock()
	if !strings.Contains(cmds, `"command":"menu"`) {
		t.Errorf("no registró los comandos tras reconectar: %q", cmds)
	}
}

func TestNetHint(t *testing.T) {
	for in, want := range map[string]string{"dial tcp: lookup api.telegram.org: no such host": "DNS", "context deadline exceeded": "cortafuegos",
		"connection refused": "rechazada", "x509: certificate": "certificado", "otra cosa": ""} {
		if got := netHint(fmt.Errorf("%s", in)); (want == "" && got != "") || !strings.Contains(got, want) {
			t.Errorf("%q -> %q", in, got)
		}
	}
}
