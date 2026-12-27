// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// MinRec: tráfico agregado de un minuto (bytes) para un servicio.
type MinRec struct {
	Lan, Wan float64
	Peak     float64 // bytes/s máximos dentro del minuto
	Streams  int     // máximo de reproducciones simultáneas
}

// Formato: un fichero por día UTC, traffic-YYYY-MM-DD.csv, con líneas
//
//	minuto_unix,servicio,bytes_lan,bytes_wan,pico_bytes_s,max_streams
const histPrefix = "traffic-"

func histFile(dir string, unix int64) string {
	return filepath.Join(dir, histPrefix+time.Unix(unix, 0).UTC().Format("2006-01-02")+".csv")
}

// ---- Grabador (daemon) ----

type Recorder struct {
	dir       string
	retention int
	start     int64
	last      map[string]int64
	streams   map[string]map[int64]int
	lastClean time.Time
}

func NewRecorder(dir string, retentionDays int) (*Recorder, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	r := &Recorder{dir: dir, retention: retentionDays, start: time.Now().Unix() / 60,
		last: map[string]int64{}, streams: map[string]map[int64]int{}}
	// Último minuto ya guardado por servicio (para no duplicar tras reiniciar).
	files, _ := filepath.Glob(filepath.Join(dir, histPrefix+"*.csv"))
	sort.Strings(files)
	if n := len(files); n > 0 {
		for _, f := range files[max(0, n-2):] {
			forEachLine(f, func(min int64, svc string, _ MinRec) {
				if min > r.last[svc] {
					r.last[svc] = min
				}
			})
		}
	}
	r.clean()
	return r, nil
}

func (r *Recorder) clean() {
	r.lastClean = time.Now()
	if r.retention <= 0 {
		return
	}
	cut := time.Now().UTC().AddDate(0, 0, -r.retention).Format("2006-01-02")
	files, _ := filepath.Glob(filepath.Join(r.dir, histPrefix+"*.csv"))
	for _, f := range files {
		day := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), histPrefix), ".csv")
		if day < cut {
			_ = os.Remove(f)
		}
	}
}

// Record guarda los minutos ya cerrados de `tr`. Con force también el minuto en curso
// (al parar el daemon). Devuelve cuántos minutos escribió.
func (r *Recorder) Record(svc string, tr *Traffic, streams int, force bool) (int, error) {
	if tr.latest == 0 {
		return 0, nil
	}
	now := tr.latest
	cur := now / 60
	if r.streams[svc] == nil {
		r.streams[svc] = map[int64]int{}
	}
	r.streams[svc][cur] = max(r.streams[svc][cur], streams)

	limit := (now - 15) / 60 // minutos < limit están cerrados (15 s de margen por el retraso de Plex)
	if force {
		limit = cur + 1
	}
	first := r.last[svc] + 1
	if r.last[svc] == 0 {
		first = r.start
		if f := tr.firstSec(); f > 0 && f/60 < first {
			first = f / 60
		}
	}
	byFile := map[string]*strings.Builder{}
	n := 0
	for k := first; k < limit; k++ {
		m, _ := tr.MinuteBytes(k)
		m.Streams = r.streams[svc][k]
		f := histFile(r.dir, k*60)
		if byFile[f] == nil {
			byFile[f] = &strings.Builder{}
		}
		fmt.Fprintf(byFile[f], "%d,%s,%.0f,%.0f,%.0f,%d\n", k*60, svc, m.Lan, m.Wan, m.Peak, m.Streams)
		delete(r.streams[svc], k)
		r.last[svc] = k
		n++
	}
	for f, b := range byFile {
		fh, err := os.OpenFile(f, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return n, err
		}
		_, werr := fh.WriteString(b.String())
		if cerr := fh.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return n, werr
		}
	}
	if time.Since(r.lastClean) > 24*time.Hour {
		r.clean()
	}
	return n, nil
}

func forEachLine(path string, fn func(min int64, svc string, m MinRec)) {
	fh, err := os.Open(path)
	if err != nil {
		return
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		f := strings.Split(sc.Text(), ",")
		if len(f) < 6 {
			continue
		}
		ts, e1 := strconv.ParseInt(f[0], 10, 64)
		lan, e2 := strconv.ParseFloat(f[2], 64)
		wan, e3 := strconv.ParseFloat(f[3], 64)
		pk, e4 := strconv.ParseFloat(f[4], 64)
		st, e5 := strconv.Atoi(f[5])
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil {
			continue
		}
		fn(ts/60, f[1], MinRec{lan, wan, pk, st})
	}
}

// ---- Lector (TUI) ----

type History struct {
	dir    string
	data   map[string]map[int64]MinRec
	loaded time.Time
	days   int
}

func NewHistory(dir string) *History {
	return &History{dir: dir, data: map[string]map[int64]MinRec{}}
}

// Refresh recarga los últimos `days` días si los datos tienen más de un minuto o se piden más días.
func (h *History) Refresh(days int) {
	if days <= h.days && time.Since(h.loaded) < time.Minute {
		return
	}
	h.days, h.loaded = max(days, h.days), time.Now()
	data := map[string]map[int64]MinRec{}
	for d := 0; d <= h.days; d++ {
		f := histFile(h.dir, time.Now().AddDate(0, 0, -d).Unix())
		forEachLine(f, func(min int64, svc string, m MinRec) {
			if data[svc] == nil {
				data[svc] = map[int64]MinRec{}
			}
			data[svc][min] = m
		})
	}
	h.data = data
}

// Minutes devuelve cuántos minutos hay cargados (para saber si hay historial).
func (h *History) Minutes() int {
	n := 0
	for _, m := range h.data {
		n += len(m)
	}
	return n
}

// Series devuelve n columnas (bytes/s medios) de la ventana de `window` s que termina en `end`,
// sumando los servicios indicados. Los minutos que no estén en disco se toman de la memoria de
// la TUI. El minuto en curso se omite por incompleto.
func (h *History) Series(svcs []string, n, window int, end int64, mem map[string]*Traffic) (lan, wan []float64) {
	lan, wan = make([]float64, n), make([]float64, n)
	cnt := make([]int, n)
	start := end - int64(window)
	for _, svc := range svcs {
		for k := start / 60; k < end/60; k++ {
			col := int((k*60 + 30 - start) * int64(n) / int64(window))
			if col < 0 || col >= n {
				continue
			}
			m, ok := h.data[svc][k]
			if !ok && mem[svc] != nil {
				m, ok = mem[svc].MinuteBytes(k)
			}
			if !ok {
				continue
			}
			lan[col] += m.Lan
			wan[col] += m.Wan
		}
	}
	for k := start / 60; k < end/60; k++ {
		col := int((k*60 + 30 - start) * int64(n) / int64(window))
		if col >= 0 && col < n {
			cnt[col]++
		}
	}
	for i := range lan {
		if cnt[i] > 0 {
			lan[i] /= float64(cnt[i] * 60)
			wan[i] /= float64(cnt[i] * 60)
		}
	}
	return
}
