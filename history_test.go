// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestRecorderAndHistory(t *testing.T) {
	dir := t.TempDir()
	rec, err := NewRecorder(dir, 365)
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTraffic()
	base := (time.Now().Unix()/60 - 10) * 60 // hace 10 minutos, alineado
	rec.start = base / 60
	for s := int64(0); s < 5*60; s++ { // 5 minutos de 1000 B/s LAN y 500 B/s WAN
		tr.set(base+s, 1000, 500)
	}
	tr.set(base+3*60+7, 4000, 0)                                          // pico dentro del minuto 3
	if n, err := rec.Record("plex", tr, 2, false); err != nil || n != 4 { // el minuto 4 aún no está cerrado (margen 15 s)
		t.Fatalf("escritos %d err %v", n, err)
	}
	if n, _ := rec.Record("plex", tr, 2, true); n != 1 { // force escribe el minuto en curso
		t.Fatalf("force escribió %d", n)
	}
	if n, _ := rec.Record("plex", tr, 2, true); n != 0 { // no duplica
		t.Fatalf("duplicó %d", n)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "traffic-*.csv"))
	if len(files) == 0 {
		t.Fatal("sin ficheros")
	}
	// Reiniciar el grabador no debe repetir minutos.
	rec2, _ := NewRecorder(dir, 365)
	if rec2.last["plex"] != base/60+4 {
		t.Errorf("último minuto %d, esperaba %d", rec2.last["plex"], base/60+4)
	}

	h := NewHistory(dir)
	h.Refresh(1)
	if h.Minutes() != 5 {
		t.Fatalf("minutos cargados %d", h.Minutes())
	}
	m := h.data["plex"][base/60+3]
	if m.Lan != 59*1000+4000 || m.Wan != 59*500 || m.Peak != 4000 { // un segundo sustituido por 4000/0
		t.Errorf("minuto 3: %+v", m)
	}
	end := base + 10*60
	if got := h.data["plex"][base/60+4].Streams; got != 2 {
		t.Errorf("streams del minuto 4: %d", got)
	}
	lan, wan := h.Series([]string{"plex"}, 10, 10*60, end, nil)
	if lan[0] < 999 || lan[0] > 1001 || wan[0] < 499 || wan[0] > 501 || lan[9] != 0 {
		t.Errorf("serie: %v %v", lan, wan)
	}
	// Minutos que no están en disco se toman de la memoria.
	mem := NewTraffic()
	for s := int64(0); s < 60; s++ {
		mem.set(base+8*60+s, 600, 0)
	}
	lan, _ = h.Series([]string{"plex"}, 10, 10*60, end, map[string]*Traffic{"plex": mem})
	if lan[8] != 600 {
		t.Errorf("memoria: %v", lan)
	}
}

func TestRetention(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "traffic-2020-01-01.csv")
	cur := histFile(dir, time.Now().Unix())
	os.WriteFile(old, []byte("1,plex,1,1,1,1\n"), 0o644)
	os.WriteFile(cur, []byte("1,plex,1,1,1,1\n"), 0o644)
	if _, err := NewRecorder(dir, 30); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("el fichero antiguo debería borrarse")
	}
	if _, err := os.Stat(cur); err != nil {
		t.Error("el fichero actual debe conservarse")
	}
}

func TestNavidromeSource(t *testing.T) {
	var gotAuth bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/rest/getNowPlaying" {
			w.WriteHeader(404)
			return
		}
		if q.Get("p") != "" || q.Get("t") == "" || q.Get("s") == "" {
			t.Errorf("autenticación incorrecta: %v", q) // nunca se envía la contraseña en claro
		}
		gotAuth = true
		if q.Get("u") != "miguel" {
			fmt.Fprint(w, `{"subsonic-response":{"status":"failed","error":{"code":40,"message":"Wrong username or password"}}}`)
			return
		}
		fmt.Fprint(w, `{"subsonic-response":{"status":"ok","version":"1.16.1","serverVersion":"0.53.3","nowPlaying":{"entry":[
		 {"title":"Time","artist":"Pink Floyd","duration":413,"bitRate":320,"username":"marta","minutesAgo":1,"playerName":"Feishin"}]}}}`)
	}))
	defer srv.Close()
	sn := NewNavidromeSource(srv.URL, "miguel", "secreto").Poll()
	if !gotAuth || !sn.Online || sn.Version != "0.53.3" || len(sn.Sessions) != 1 {
		t.Fatalf("poll: %+v", sn)
	}
	s := sn.Sessions[0]
	if s.Svc != "navidrome" || s.User != "marta" || s.Title != "Pink Floyd - Time" || s.Kbps != 320 || s.Player != "Feishin" {
		t.Errorf("sesión: %+v", s)
	}
	bad := NewNavidromeSource(srv.URL, "otro", "x").Poll()
	if bad.Online || !strings.Contains(bad.Err, "40") {
		t.Errorf("credenciales malas: %+v", bad)
	}
	none := NewNavidromeSource(srv.URL, "", "").Poll()
	if none.Online || !strings.Contains(none.Err, "credenciales") {
		t.Errorf("sin credenciales: %+v", none)
	}
}

func TestNavidromeEstimate(t *testing.T) {
	n := NewNavidromeSource("http://127.0.0.1:4533", "", "")
	sn := Snapshot{Svc: "navidrome", Sessions: []Session{{Kbps: 320, Duration: 100000}},
		Conns: []ConnInfo{{LAN: true}, {LAN: false}}}
	n.traffic(&sn, time.Now())
	var lan, wan int64
	for _, p := range sn.BW {
		if p.Lan {
			lan += p.Bytes
		} else {
			wan += p.Bytes
		}
	}
	if sn.BWSrc != "estimado" || lan != 20000 || wan != 20000 { // 320 kb/s = 40000 B/s repartido 50/50
		t.Errorf("estimación: %s lan=%d wan=%d", sn.BWSrc, lan, wan)
	}
}

func TestDemoBothServices(t *testing.T) {
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	defer s.Fini()
	s.SetSize(120, 36)
	a := newApp(s, Config{Demo: true, Interval: time.Second, DataDir: t.TempDir()})
	for _, src := range buildSources(Config{Demo: true}) {
		a.apply(src.Poll())
	}
	a.layout()
	a.draw()
	out := dump(s)
	if os.Getenv("DUMP") != "" {
		fmt.Print(out)
	}
	for _, w := range []string{"Navidrome", "Pink Floyd - Time", "Navi", "Plex", "Historial"} {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q", w)
		}
	}
	for _, v := range []string{"plex", "navidrome", "all"} {
		a.setView(v)
		a.draw()
	}
	a.setView("navidrome")
	a.draw()
	if !strings.Contains(dump(s), "Navidrome · ahora") {
		t.Error("el filtro por servicio no aparece en la cabecera")
	}
	for i := range windows { // todas las ventanas, incluidas 7 y 30 días sin historial
		a.setWindow(i)
		a.draw()
	}
	if !strings.Contains(dump(s), "sin historial") {
		t.Error("30 d sin historial debería avisar")
	}
}
