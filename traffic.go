// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

// Traffic guarda el tráfico por segundo (LAN/WAN) en bytes/s.
type Traffic struct {
	sec       map[int64]*[2]float64 // [0]=LAN [1]=WAN
	latest    int64
	lastFill  int64
	TotalLan  float64
	TotalWan  float64
	Peak      float64
	HaveStats bool
}

func NewTraffic() *Traffic { return &Traffic{sec: map[int64]*[2]float64{}} }

func (t *Traffic) set(at int64, lan, wan float64) {
	v := t.sec[at]
	if v == nil {
		v = &[2]float64{}
		t.sec[at] = v
	}
	t.TotalLan += lan - v[0]
	t.TotalWan += wan - v[1]
	v[0], v[1] = lan, wan
	if lan+wan > t.Peak {
		t.Peak = lan + wan
	}
	if at > t.latest {
		t.latest = at
	}
}

// ApplyStats incorpora puntos de /statistics/bandwidth (idempotente por segundo).
func (t *Traffic) ApplyStats(pts []BWPoint) {
	agg := map[int64]*[2]float64{}
	for _, p := range pts {
		v := agg[p.At]
		if v == nil {
			v = &[2]float64{}
			agg[p.At] = v
		}
		if p.Lan {
			v[0] += float64(p.Bytes)
		} else {
			v[1] += float64(p.Bytes)
		}
	}
	for at, v := range agg {
		t.set(at, v[0], v[1])
	}
	t.HaveStats = true
	t.prune()
}

// ApplyFallback rellena hasta `now` con la suma de bitrates de las sesiones (bytes/s).
func (t *Traffic) ApplyFallback(now int64, lan, wan float64) {
	if t.lastFill == 0 || now-t.lastFill > 600 {
		t.lastFill = now - 1
	}
	for s := t.lastFill + 1; s <= now; s++ {
		t.set(s, lan, wan)
	}
	t.lastFill = now
	t.prune()
}

func (t *Traffic) prune() {
	if len(t.sec) < 12000 {
		return
	}
	for at := range t.sec {
		if at < t.latest-10900 {
			delete(t.sec, at)
		}
	}
}

// Series devuelve n columnas que cubren los últimos `window` segundos (la más antigua primero).
// Cada columna es la media de los segundos que le corresponden; si hay más columnas que
// segundos, cada segundo se estira a varias columnas.
func (t *Traffic) Series(n, window int) (lan, wan []float64) {
	lan, wan = make([]float64, n), make([]float64, n)
	if t.latest == 0 || window < 1 || n < 1 {
		return
	}
	for i := 0; i < n; i++ {
		s0 := i * window / n
		s1 := (i + 1) * window / n
		if s1 <= s0 {
			s1 = s0 + 1
		}
		var sl, sw float64
		for s := s0; s < s1; s++ {
			if v, ok := t.sec[t.latest-int64(window-1-s)]; ok {
				sl += v[0]
				sw += v[1]
			}
		}
		lan[i], wan[i] = sl/float64(s1-s0), sw/float64(s1-s0)
	}
	return
}

// Current: media de los últimos 3 segundos.
func (t *Traffic) Current() (lan, wan float64) {
	if t.latest == 0 {
		return
	}
	for j := int64(0); j < 3; j++ {
		if v, ok := t.sec[t.latest-j]; ok {
			lan += v[0]
			wan += v[1]
		}
	}
	return lan / 3, wan / 3
}
