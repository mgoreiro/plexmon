// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"strings"
	"testing"
	"time"
)

func waitText(f *fakeTG, want string) bool {
	for i := 0; i < 100; i++ {
		if strings.Contains(f.all(), want) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func TestObserveNotifiesNewPlaybacksOnly(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.smu.Lock()
	b.notify = NotifyCfg{Plex: true}
	b.smu.Unlock()
	s1 := Session{Svc: "plex", ID: "1", User: "ana", Title: "Dune <2>", Player: "Salón", Product: "Plex Web", Platform: "Chrome",
		Address: "85.1.2.3", Kbps: 8200, Mode: "Transcode"}
	snap := func(ss ...Session) Snapshot { return Snapshot{Svc: "plex", Online: true, Sessions: ss} }

	b.Observe(snap(s1)) // referencia: lo que ya suena al arrancar no avisa
	time.Sleep(100 * time.Millisecond)
	if strings.Contains(f.all(), "nueva reproducción") {
		t.Fatal("avisó de una reproducción previa al arranque")
	}
	s2 := Session{Svc: "plex", ID: "2", User: "luis", Title: "Alien", Player: "iPad", Local: true, Address: "192.168.1.9", Kbps: 4000, Mode: "Directo"}
	b.Observe(snap(s1, s2))
	if !waitText(f, "Alien") {
		t.Fatalf("no avisó de la nueva: %s", f.all())
	}
	all := f.all()
	for _, w := range []string{"nueva reproducción", "luis", "iPad", "192.168.1.9 (LAN)", "4.0 Mb/s", "Directo"} {
		if !strings.Contains(all, w) {
			t.Errorf("falta %q en %s", w, all)
		}
	}
	n := strings.Count(f.all(), "nueva reproducción")
	b.Observe(snap(s1, s2))                         // sin cambios: no repite
	b.Observe(Snapshot{Svc: "plex", Online: false}) // error: no cambia la referencia
	b.Observe(snap(s1, s2))
	time.Sleep(100 * time.Millisecond)
	if strings.Count(f.all(), "nueva reproducción") != n {
		t.Error("repitió el aviso")
	}
}

func TestObserveRespectsPerServiceSwitch(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.smu.Lock()
	b.notify = NotifyCfg{Navidrome: true} // Plex desactivado
	b.smu.Unlock()
	b.Observe(Snapshot{Svc: "plex", Online: true})
	b.Observe(Snapshot{Svc: "plex", Online: true, Sessions: []Session{{Svc: "plex", ID: "9", Title: "NoDebeAvisar"}}})
	b.Observe(Snapshot{Svc: "navidrome", Online: true})
	b.Observe(Snapshot{Svc: "navidrome", Online: true, Sessions: []Session{{Svc: "navidrome", User: "m", Player: "miapp", Title: "Artista - Tema", Kbps: 320}}})
	if !waitText(f, "Artista - Tema") {
		t.Fatalf("Navidrome activado y no avisó: %s", f.all())
	}
	if strings.Contains(f.all(), "NoDebeAvisar") {
		t.Error("avisó de Plex estando desactivado")
	}
}

func TestNotifyMenuTogglePersists(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.LoadState(t.TempDir())
	b.Handle(42, "/menu", time.Now())
	b.HandleCallback(42, 1, "cb", "w", time.Now())
	if !strings.Contains(lastText(f), "Plex: ❌") {
		t.Fatalf("vista: %s", lastText(f))
	}
	b.HandleCallback(42, 1, "cb", "w:plex", time.Now())
	if !strings.Contains(lastText(f), "Plex: ✅") || strings.Contains(lastText(f), "Navidrome: ✅") {
		t.Fatalf("tras alternar: %s", lastText(f))
	}
	// Reinicio del daemon: el estado guardado se recupera.
	b2, _ := testBot(t, f)
	b2.LoadState(b.stateDir)
	if !b2.notify.Plex || b2.notify.Navidrome {
		t.Errorf("no se recuperó: %+v", b2.notify)
	}
	b.HandleCallback(42, 1, "cb", "w:inexistente", time.Now())
	if err := b.toggleNotify("inexistente"); err == nil {
		t.Error("aceptó un servicio desconocido")
	}
}
