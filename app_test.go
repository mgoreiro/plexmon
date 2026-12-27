// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

const sessionsJSON = `{"MediaContainer":{"size":2,"Metadata":[
 {"type":"episode","title":"The Jedi","grandparentTitle":"The Mandalorian","parentIndex":2,"index":5,
  "viewOffset":900000,"duration":3000000,
  "User":{"title":"ana"},
  "Player":{"address":"192.168.1.41","product":"Plex for Android","platform":"Android","title":"Salon TV","state":"playing","local":true},
  "Session":{"id":"s1","bandwidth":18000,"location":"lan"},
  "Media":[{"bitrate":18000,"Part":[{"decision":"directplay"}]}]},
 {"type":"movie","title":"Oppenheimer","year":2023,"viewOffset":100,"duration":1000,
  "User":{"title":"luis"},
  "Player":{"address":"10.0.0.2","remotePublicAddress":"88.12.45.201","product":"Plex Web","title":"Chrome","state":"paused","local":false},
  "Session":{"id":"s2","bandwidth":8000,"location":"wan"},
  "TranscodeSession":{"videoDecision":"transcode","audioDecision":"copy"}}
]}}`

func mockPlex(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "tok" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `{"MediaContainer":{"friendlyName":"Mi Plex","version":"1.40.1"}}`)
		case "/status/sessions":
			fmt.Fprint(w, sessionsJSON)
		case "/statistics/bandwidth":
			if r.URL.Query().Get("timespan") != "6" {
				t.Error("timespan esperado 6")
			}
			now := time.Now().Unix()
			fmt.Fprintf(w, `{"MediaContainer":{"StatisticsBandwidth":[
			 {"at":%d,"lan":true,"bytes":2000000,"timespan":6},
			 {"at":%d,"lan":false,"bytes":1000000,"timespan":6},
			 {"at":%d,"lan":true,"bytes":1,"timespan":4}]}}`, now-1, now-1, now-1)
		default:
			w.WriteHeader(404)
		}
	}))
}

func TestPlexSource(t *testing.T) {
	srv := mockPlex(t)
	defer srv.Close()
	sn := NewPlexSource(srv.URL, "tok", 1).Poll()
	if !sn.Online || sn.Name != "Mi Plex" || sn.Version != "1.40.1" {
		t.Fatalf("servidor: %+v", sn)
	}
	if len(sn.Sessions) != 2 {
		t.Fatalf("sesiones: %d", len(sn.Sessions))
	}
	s0, s1 := sn.Sessions[0], sn.Sessions[1]
	if s0.Title != "The Mandalorian S02E05 The Jedi" || s0.Mode != "Directo" || !s0.Local || s0.Kbps != 18000 {
		t.Errorf("s0: %+v", s0)
	}
	if s1.Title != "Oppenheimer (2023)" || s1.Mode != "Transcode" || s1.Address != "88.12.45.201" || s1.State != "paused" {
		t.Errorf("s1: %+v", s1)
	}
	if len(sn.BW) != 2 { // el punto con timespan=4 se descarta
		t.Errorf("BW: %+v", sn.BW)
	}
	bad := NewPlexSource(srv.URL, "malo", 1).Poll()
	if bad.Online || !strings.Contains(bad.Err, "401") {
		t.Errorf("esperaba error 401: %+v", bad)
	}
}

func TestTraffic(t *testing.T) {
	tr := NewTraffic()
	tr.ApplyStats([]BWPoint{{100, true, 1000}, {100, false, 500}, {101, true, 2000}})
	tr.ApplyStats([]BWPoint{{100, true, 1000}, {100, false, 500}, {101, true, 2000}}) // idempotente
	if tr.TotalLan != 3000 || tr.TotalWan != 500 {
		t.Errorf("totales %v %v", tr.TotalLan, tr.TotalWan)
	}
	lan, wan := tr.Series(3, 3)
	if lan[2] != 2000 || lan[1] != 1000 || wan[1] != 500 || lan[0] != 0 {
		t.Errorf("serie %v %v", lan, wan)
	}
}

func TestParsers(t *testing.T) {
	ss := "0 0 [::ffff:192.168.1.2]:32400 [::ffff:192.168.1.50]:51234\n\t cubic bytes_sent:5000 bytes_acked:5000 bytes_received:300 rtt:1\n" +
		"0 0 192.168.1.2:32400 88.1.2.3:40000\n\t cubic bytes_sent:10 bytes_received:20\n" +
		"0 0 192.168.1.2:9999 1.1.1.1:1\n"
	c := parseSS(ss, 32400)
	if len(c) != 2 || c[0].IP != "192.168.1.50" || c[0].Port != "51234" || c[0].Tx != 5000 || c[0].Rx != 300 || !c[0].HasBytes {
		t.Fatalf("ss: %+v", c)
	}
	mac := "tcp4  0  0  192.168.1.2.32400  192.168.1.50.51234  ESTABLISHED\n" +
		"tcp6  0  0  fe80::1%lo0.32400  fe80::2%lo0.5000  ESTABLISHED\n" +
		"tcp4  0  0  192.168.1.2.8080  1.1.1.1.5  ESTABLISHED\n" +
		"tcp4  0  0  *.32400  *.*  LISTEN\n"
	m := parseNetstat(mac, 32400, true)
	if len(m) != 2 || m[0].IP != "192.168.1.50" || m[0].Port != "51234" {
		t.Fatalf("netstat mac: %+v", m)
	}
	lin := "tcp 0 0 10.0.0.1:32400 10.0.0.9:4444 ESTABLISHED\n"
	if l := parseNetstat(lin, 32400, false); len(l) != 1 || l[0].IP != "10.0.0.9" {
		t.Fatalf("netstat linux: %+v", l)
	}
}

func dump(s tcell.SimulationScreen) string {
	cells, w, h := s.GetContents()
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := cells[y*w+x].Runes
			if len(r) == 0 || r[0] == 0 {
				b.WriteRune(' ')
			} else {
				b.WriteRune(r[0])
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestRender(t *testing.T) {
	for _, sz := range [][2]int{{120, 36}, {80, 24}} {
		s := tcell.NewSimulationScreen("UTF-8")
		if err := s.Init(); err != nil {
			t.Fatal(err)
		}
		s.SetSize(sz[0], sz[1])
		a := newApp(s, Config{URL: "http://127.0.0.1:32400", Interval: time.Second})
		src := NewDemoSource()
		a.apply(src.Poll())
		a.layout()
		a.draw()
		out := dump(s)
		if os.Getenv("DUMP") != "" {
			fmt.Printf("---- %dx%d ----\n%s", sz[0], sz[1], out)
		}
		for _, want := range []string{"Servidor", "Sesiones activas", "Tráfico", "Conexiones TCP", "mandalorian"} {
			if !strings.Contains(strings.ToLower(out), strings.ToLower(want)) {
				t.Errorf("%dx%d: falta %q", sz[0], sz[1], want)
			}
		}
		// menú desplegado y zoom no deben provocar pánico
		a.openMenu(1)
		a.layout()
		a.draw()
		if os.Getenv("DUMP") != "" && sz[0] == 80 {
			fmt.Printf("---- menu ----\n%s", dump(s))
		}
		a.menuOpen = false
		if sz[0] == 80 {
			a.dlg = true
			a.draw()
			if os.Getenv("DUMP") != "" {
				fmt.Printf("---- dialogo ----\n%s", dump(s))
			}
			a.dlg = false
		}
		a.zoom = true
		a.focus = wGraph
		a.layout()
		a.draw()
		if os.Getenv("DUMP") != "" && sz[0] == 120 {
			fmt.Printf("---- zoom gráfica ----\n%s", dump(s))
		}
		a.dlg = true
		a.draw()
		s.Fini()
	}
}

func TestThemes(t *testing.T) {
	names := []string{"auto"}
	for _, th := range themes {
		names = append(names, th.name)
	}
	for _, n := range names {
		s := tcell.NewSimulationScreen("UTF-8")
		if err := s.Init(); err != nil {
			t.Fatal(err)
		}
		s.SetSize(100, 30)
		a := newApp(s, Config{Interval: time.Second, Theme: n})
		a.apply(NewDemoSource().Poll())
		a.layout()
		a.draw()
		a.openMenu(3)
		a.draw()
		a.nextTheme()
		a.draw()
		s.Fini()
	}
	p, _, w := resolvePalette("turbo", 256, map[string]string{"blue": "#102030", "lgray": "250", "x": "1", "red": "zz"})
	if len(w) != 2 || p.blue != rgb(16, 32, 48) || p.lgray != pc(250) {
		t.Errorf("overrides: %v %v", w, p.blue)
	}
	if autoTheme(1<<24) != "turbo" || autoTheme(256) != "xterm256" || autoTheme(8) != "ansi" {
		t.Error("auto")
	}
}

func TestWindows(t *testing.T) {
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	defer s.Fini()
	s.SetSize(100, 30)
	a := newApp(s, Config{Interval: time.Second})
	a.apply(NewDemoSource().Poll())
	a.layout()
	for i := range windows {
		a.setWindow(i)
		a.draw()
		out := dump(s)
		if !strings.Contains(out, "ventana "+fmtWindow(windows[i])) {
			t.Errorf("ventana %d no aparece en la cabecera", windows[i])
		}
		if i == 6 && os.Getenv("DUMP") != "" {
			fmt.Print(out)
		}
	}
}

func TestDialogs(t *testing.T) {
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	defer s.Fini()
	s.SetSize(80, 24)
	a := newApp(s, Config{Interval: time.Second})
	a.apply(NewDemoSource().Poll())
	a.layout()
	a.openDlg(dlgAbout)
	a.draw()
	out := dump(s)
	if os.Getenv("DUMP") != "" {
		fmt.Print(out)
	}
	for _, w := range []string{"Miguel Gonzalez Oreiro", "mgoreiro@gmail.com", repoURL, "Licencia", "Teclas", "Aceptar", "Monitor en tiempo real"} {
		if !strings.Contains(out, w) {
			t.Errorf("about: falta %q", w)
		}
	}
	// pulsar el botón Licencia con el ratón
	b := a.dlgBtns[0].r
	a.onMouse(tcell.NewEventMouse(b.x+2, b.y, tcell.Button1, 0))
	a.draw()
	if a.dlgKind != dlgLicense || !strings.Contains(dump(s), "GNU GENERAL PUBLIC LICENSE") {
		t.Fatal("no se abrió el visor de licencia")
	}
	a.dlgKey(tcell.NewEventKey(tcell.KeyEnd, 0, 0))
	a.draw()
	out = dump(s)
	if os.Getenv("DUMP") != "" {
		fmt.Print(out)
	}
	if !strings.Contains(out, "100%") {
		t.Error("el visor no llegó al final")
	}
	a.dlgKey(tcell.NewEventKey(tcell.KeyEsc, 0, 0))
	if a.dlg {
		t.Error("Esc debería cerrar")
	}
	a.openDlg(dlgKeys)
	a.draw()
	if !strings.Contains(dump(s), "Tema:") {
		t.Error("keys: falta tema")
	}
}
