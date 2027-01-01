// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDiskAlerts(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	mk := func(pct int) SysStats {
		return SysStats{At: time.Now(), Disks: []DiskUse{{Path: "/Volumes/Datos", Total: 1000 << 30, Used: uint64(pct) * 10 << 30}}}
	}
	b.ObserveResources(mk(50))
	time.Sleep(60 * time.Millisecond)
	if strings.Contains(f.all(), "Disco casi lleno") {
		t.Fatal("avisó con el disco al 50%")
	}
	b.ObserveResources(mk(93))
	if !waitText(f, "Disco casi lleno") || !strings.Contains(f.all(), "/Volumes/Datos") {
		t.Fatalf("no avisó: %s", f.all())
	}
	n := strings.Count(f.all(), "casi lleno")
	b.ObserveResources(mk(95)) // sigue lleno: no repite
	b.ObserveResources(mk(91)) // histéresis: aún no se considera recuperado
	time.Sleep(80 * time.Millisecond)
	if strings.Count(f.all(), "casi lleno") != n || strings.Contains(f.all(), "vuelve a") {
		t.Fatalf("repitió o recuperó antes de tiempo: %s", f.all())
	}
	b.ObserveResources(mk(80))
	if !waitText(f, "vuelve a 80%") {
		t.Fatalf("no avisó de la recuperación: %s", f.all())
	}
	// desactivado con disk_pct = 0
	zero := 0
	b.alerts.DiskPct = &zero
	b.ObserveResources(mk(99))
	time.Sleep(60 * time.Millisecond)
	if strings.Count(f.all(), "casi lleno") != n {
		t.Error("avisó con el aviso desactivado")
	}
}

func TestWANAlert(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.wanStep(100, 80)
	b.wanStep(100, 80)
	time.Sleep(60 * time.Millisecond)
	if strings.Contains(f.all(), "WAN alto") {
		t.Fatal("avisó antes de 3 lecturas seguidas")
	}
	b.wanStep(100, 80)
	if !waitText(f, "Tráfico WAN alto") {
		t.Fatalf("no avisó: %s", f.all())
	}
	b.wanStep(120, 80) // no repite
	b.wanStep(85, 80)  // por encima del 90 % del límite: sigue en alerta
	b.wanStep(10, 80)
	if !waitText(f, "baja a 10.0") {
		t.Fatalf("no avisó de la bajada: %s", f.all())
	}
	if strings.Count(f.all(), "WAN alto") != 1 {
		t.Error("repitió el aviso")
	}
}

func TestHistoryAlert(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.HistoryResult(errors.New("disk full"))
	b.HistoryResult(errors.New("disk full"))
	if !waitText(f, "No se puede escribir el historial") {
		t.Fatal("no avisó")
	}
	b.HistoryResult(nil)
	if !waitText(f, "vuelve a escribirse") {
		t.Fatal("no avisó de la recuperación")
	}
	if strings.Count(f.all(), "No se puede escribir") != 1 {
		t.Error("repitió el aviso")
	}
}

func TestNewVersionAlertOnce(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.LoadState(t.TempDir())
	fakeRelease(t, make([]byte, 100), false) // publica v9.9.9
	b.checkNewVersion()
	if !waitText(f, "Versión 9.9.9 disponible") {
		t.Fatalf("no avisó: %s", f.all())
	}
	b.checkNewVersion() // ya avisado
	time.Sleep(60 * time.Millisecond)
	if strings.Count(f.all(), "9.9.9 disponible") != 1 {
		t.Error("repitió el aviso")
	}
	// Tras reiniciar el daemon tampoco repite.
	b2, _ := testBot(t, f)
	b2.LoadState(b.stateDir)
	b2.checkNewVersion()
	time.Sleep(60 * time.Millisecond)
	if strings.Count(f.all(), "9.9.9 disponible") != 1 {
		t.Error("repitió el aviso tras reiniciar")
	}
	off := false
	b3, _ := testBot(t, f)
	b3.alerts.UpdateCheck = &off
	if b3.alerts.updateOn() {
		t.Error("update_check=false debe desactivarlo")
	}
}

func TestResourceHistoryRoundTrip(t *testing.T) {
	dir := t.TempDir()
	r := NewResRecorder(dir, 30)
	base := time.Now().Truncate(time.Minute).Add(-10 * time.Minute)
	for i := 0; i < 3; i++ { // 3 minutos, 2 lecturas cada uno
		for j := 0; j < 2; j++ {
			s := SysStats{At: base.Add(time.Duration(i)*time.Minute + time.Duration(j*15)*time.Second), HaveCPU: true, CPU: float64(10 * (i + 1)),
				MemTotal: 100, MemUsed: 50, Disks: []DiskUse{{Path: "/", Total: 100, Used: uint64(60 + i)}},
				Procs: []ProcUse{{Name: "Plex", CPU: 20, RSS: 1000}}}
			if err := r.Add(s); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := r.Flush(); err != nil {
		t.Fatal(err)
	}
	recs := LoadResources(dir, base.Add(-time.Minute), time.Now())
	if len(recs) != 3 {
		t.Fatalf("minutos = %d, quiero 3", len(recs))
	}
	if recs[1].CPU != 20 || recs[1].Mem != 50 || recs[2].Disk != 62 || recs[0].PlexCPU != 20 || recs[0].PlexRSS != 1000 {
		t.Errorf("valores: %+v", recs)
	}
	cpu, _, disk := bucketResources(recs, base, base.Add(10*time.Minute), 10)
	nan := 0
	for _, v := range cpu {
		if math.IsNaN(v) {
			nan++
		}
	}
	if nan != 7 || disk[0] != 60 {
		t.Errorf("columnas: NaN=%d cpu=%v", nan, cpu)
	}
	png, err := renderLines("Recursos", "prueba", []lineSeries{{"CPU", chCPU, cpu}}, base, base.Add(10*time.Minute))
	if err != nil || len(png) < 500 || string(png[1:4]) != "PNG" {
		t.Errorf("gráfica: %v (%d bytes)", err, len(png))
	}
	if _, err := renderLines("x", "", []lineSeries{{"CPU", chCPU, []float64{math.NaN(), math.NaN()}}}, base, base); err == nil {
		t.Error("una gráfica sin datos debe dar error")
	}
}

func TestExportAndResourcesCommand(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	dir := t.TempDir()
	b.stateDir = dir
	now := time.Now()
	min := now.Add(-30*time.Minute).Unix() / 60
	os.WriteFile(histFile(dir, min*60), []byte(strings.Join([]string{
		"" + itoa(min*60) + ",plex,1000,2000,500,2",
		"" + itoa((min-100000)*60) + ",plex,9,9,9,9", // fuera del período
	}, "\n")+"\n"), 0o644)
	r := NewResRecorder(dir, 30)
	r.Add(SysStats{At: now.Add(-20 * time.Minute), HaveCPU: true, CPU: 42, MemTotal: 10, MemUsed: 5})
	r.Flush()

	b.Handle(42, "/exportar 1h", now)
	f.mu.Lock()
	var names []string
	for n := range f.docs {
		names = append(names, n)
	}
	tr := ""
	for n, c := range f.docs {
		if strings.Contains(n, "trafico") {
			tr = c
		}
	}
	f.mu.Unlock()
	if len(names) != 2 {
		t.Fatalf("documentos enviados: %v", names)
	}
	if !strings.Contains(tr, "fecha_utc,servicio") || !strings.Contains(tr, ",plex,1000,2000,500,2") || strings.Contains(tr, ",9,9,9,9") {
		t.Errorf("CSV de tráfico: %q", tr)
	}

	// /recursos con período manda texto y gráfica
	b.sys = NewSysMonitor()
	b.sys.mu.Lock()
	b.sys.last, b.sys.have = demoSys(now), true
	b.sys.mu.Unlock()
	b.Handle(42, "/recursos 1h", now)
	f.mu.Lock()
	photos := len(f.photos)
	f.mu.Unlock()
	if photos != 1 {
		t.Errorf("gráficas enviadas: %d", photos)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
