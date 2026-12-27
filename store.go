// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"sync"
	"time"
)

// Store reúne el estado vivo del daemon (tráfico en memoria + últimas instantáneas) y el historial
// en disco. Es seguro para uso concurrente: el bucle de sondeo escribe y el bot lee.
type Store struct {
	mu    sync.Mutex
	trs   map[string]*Traffic
	snaps map[string]Snapshot
	hist  *History
	svcs  []string
}

type Summary struct {
	Svc        string
	Lan, Wan   float64 // bytes
	Peak       float64 // bytes/s (máximo por segundo dentro de un minuto)
	PeakAt     int64
	MaxStreams int
	Minutes    int // minutos con datos
}

func NewStore(histDir string, svcs []string) *Store {
	s := &Store{trs: map[string]*Traffic{}, snaps: map[string]Snapshot{}, hist: NewHistory(histDir), svcs: svcs}
	for _, sv := range svcs {
		s.trs[sv] = NewTraffic()
	}
	return s
}

// Ingest incorpora una instantánea y, si hay grabador, guarda los minutos cerrados.
func (s *Store) Ingest(sn Snapshot, rec *Recorder) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tr := s.trs[sn.Svc]
	if tr == nil {
		tr = NewTraffic()
		s.trs[sn.Svc] = tr
	}
	tr.ingest(sn)
	s.snaps[sn.Svc] = sn
	if rec == nil {
		return 0, nil
	}
	return rec.Record(sn.Svc, tr, len(sn.Sessions), false)
}

// Flush guarda el minuto en curso (al parar el daemon).
func (s *Store) Flush(rec *Recorder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for svc, tr := range s.trs {
		_, _ = rec.Record(svc, tr, 0, true)
	}
}

// Live devuelve copias de las últimas instantáneas y la tasa actual (LAN, WAN en bytes/s).
func (s *Store) Live() (map[string]Snapshot, map[string][2]float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snaps := make(map[string]Snapshot, len(s.snaps))
	for k, v := range s.snaps {
		snaps[k] = v
	}
	cur := map[string][2]float64{}
	for sv, tr := range s.trs {
		l, w := tr.Current()
		cur[sv] = [2]float64{l, w}
	}
	return snaps, cur
}

func (s *Store) mem() map[string]*Traffic { return s.trs }

// Summary agrega los minutos cerrados de [from, to) para un servicio.
func (s *Store) Summary(svc string, from, to time.Time) Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hist.Refresh(int(to.Sub(from)/(24*time.Hour)) + 2)
	out := Summary{Svc: svc}
	for k := from.Unix() / 60; k < to.Unix()/60; k++ {
		m, ok := s.hist.data[svc][k]
		if !ok && s.trs[svc] != nil {
			m, ok = s.trs[svc].MinuteBytes(k)
		}
		if !ok {
			continue
		}
		out.Minutes++
		out.Lan += m.Lan
		out.Wan += m.Wan
		if m.Peak > out.Peak {
			out.Peak, out.PeakAt = m.Peak, k*60
		}
		out.MaxStreams = max(out.MaxStreams, m.Streams)
	}
	return out
}

// Series devuelve n columnas (bytes/s medios) de la ventana que termina en `end`: memoria para
// ventanas cortas (1 s de resolución) e historial en disco para las largas.
func (s *Store) Series(svcs []string, n int, window time.Duration, end time.Time) (lan, wan []float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := int(window.Seconds())
	if w <= memWindow {
		lan, wan = make([]float64, n), make([]float64, n)
		for _, sv := range svcs {
			if tr := s.trs[sv]; tr != nil {
				l, ww := tr.Series(n, w, end.Unix())
				for i := range lan {
					lan[i] += l[i]
					wan[i] += ww[i]
				}
			}
		}
		return
	}
	s.hist.Refresh(w/86400 + 2)
	return s.hist.Series(svcs, min(n, w/60), w, end.Unix(), s.mem())
}
