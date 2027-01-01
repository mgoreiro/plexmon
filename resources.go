// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Historial de recursos del servidor: una línea por minuto (medias de CPU y RAM, disco más lleno y consumo de
// Plex/Navidrome) en resources-YYYY-MM-DD.csv, junto al historial de tráfico y con la misma retención.
//
//	minuto_unix,cpu%,ram%,disco%,plex_cpu%,plex_rss_bytes,navidrome_cpu%,navidrome_rss_bytes
const resPrefix = "resources-"

type ResRec struct {
	Min              int64
	CPU, Mem, Disk   float64
	PlexCPU, PlexRSS float64
	NaviCPU, NaviRSS float64
}

func resFile(dir string, unix int64) string {
	return filepath.Join(dir, resPrefix+time.Unix(unix, 0).UTC().Format("2006-01-02")+".csv")
}

// ResRecorder agrupa las lecturas del muestreo por minuto y las guarda al cerrarse el minuto.
type ResRecorder struct {
	dir       string
	retention int
	mu        sync.Mutex
	min       int64
	n, cpuN   int
	sum       ResRec
	lastClean time.Time
}

func NewResRecorder(dir string, retentionDays int) *ResRecorder {
	return &ResRecorder{dir: dir, retention: retentionDays}
}

func (r *ResRecorder) Add(s SysStats) error {
	if s.Err != "" || s.At.IsZero() {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	m := s.At.Unix() / 60
	var err error
	if r.n > 0 && m != r.min {
		err = r.flushLocked()
	}
	r.min = m
	r.n++
	if s.HaveCPU {
		r.sum.CPU += s.CPU
		r.cpuN++
	}
	r.sum.Mem += s.MemPct()
	d := 0.0
	for _, u := range s.Disks {
		d = math.Max(d, u.Pct())
	}
	r.sum.Disk = math.Max(r.sum.Disk, d)
	for _, p := range s.Procs {
		switch p.Name {
		case "Plex":
			r.sum.PlexCPU += p.CPU
			r.sum.PlexRSS += float64(p.RSS)
		case "Navidrome":
			r.sum.NaviCPU += p.CPU
			r.sum.NaviRSS += float64(p.RSS)
		}
	}
	return err
}

func (r *ResRecorder) Flush() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.flushLocked()
}

func (r *ResRecorder) flushLocked() error {
	if r.n == 0 {
		return nil
	}
	n := float64(r.n)
	cpu := 0.0
	if r.cpuN > 0 {
		cpu = r.sum.CPU / float64(r.cpuN)
	}
	line := fmt.Sprintf("%d,%.1f,%.1f,%.1f,%.1f,%.0f,%.1f,%.0f\n", r.min*60, cpu, r.sum.Mem/n, r.sum.Disk,
		r.sum.PlexCPU/n, r.sum.PlexRSS/n, r.sum.NaviCPU/n, r.sum.NaviRSS/n)
	r.n, r.cpuN, r.sum = 0, 0, ResRec{}
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return err
	}
	fh, err := os.OpenFile(resFile(r.dir, r.min*60), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, werr := fh.WriteString(line)
	if cerr := fh.Close(); werr == nil {
		werr = cerr
	}
	if time.Since(r.lastClean) > 24*time.Hour {
		r.lastClean = time.Now()
		r.clean()
	}
	return werr
}

func (r *ResRecorder) clean() {
	if r.retention <= 0 {
		return
	}
	cut := time.Now().UTC().AddDate(0, 0, -r.retention).Format("2006-01-02")
	files, _ := filepath.Glob(filepath.Join(r.dir, resPrefix+"*.csv"))
	for _, f := range files {
		if strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), resPrefix), ".csv") < cut {
			_ = os.Remove(f)
		}
	}
}

// LoadResources lee los minutos entre from y to (incluidos), ordenados.
func LoadResources(dir string, from, to time.Time) []ResRec {
	var out []ResRec
	for d := from.UTC().Truncate(24 * time.Hour); !d.After(to); d = d.Add(24 * time.Hour) {
		fh, err := os.Open(resFile(dir, d.Unix()))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			f := strings.Split(sc.Text(), ",")
			if len(f) < 8 {
				continue
			}
			ts, err := strconv.ParseInt(f[0], 10, 64)
			if err != nil || ts < from.Unix()-59 || ts > to.Unix() {
				continue
			}
			v := make([]float64, 7)
			ok := true
			for i := range v {
				if v[i], err = strconv.ParseFloat(f[i+1], 64); err != nil {
					ok = false
					break
				}
			}
			if ok {
				out = append(out, ResRec{ts / 60, v[0], v[1], v[2], v[3], v[4], v[5], v[6]})
			}
		}
		fh.Close()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Min < out[j].Min })
	return out
}

// bucketResources reparte los minutos en n columnas y devuelve la media de cada serie (NaN si no hay datos).
func bucketResources(recs []ResRec, from, to time.Time, n int) (cpu, mem, disk []float64) {
	cpu, mem, disk = make([]float64, n), make([]float64, n), make([]float64, n)
	cnt := make([]int, n)
	span := to.Sub(from).Seconds()
	for _, r := range recs {
		i := int((float64(r.Min*60-from.Unix()) / span) * float64(n))
		if i < 0 || i >= n {
			continue
		}
		cpu[i] += r.CPU
		mem[i] += r.Mem
		disk[i] = math.Max(disk[i], r.Disk)
		cnt[i]++
	}
	for i := range cnt {
		if cnt[i] == 0 {
			cpu[i], mem[i], disk[i] = math.NaN(), math.NaN(), math.NaN()
			continue
		}
		cpu[i] /= float64(cnt[i])
		mem[i] /= float64(cnt[i])
	}
	return
}

// ---- Gráfica de líneas (porcentajes) ----

type lineSeries struct {
	Name string
	Col  color.Color
	Vals []float64 // NaN = sin datos
}

var (
	chCPU  = color.RGBA{122, 162, 247, 255}
	chRAM  = color.RGBA{187, 154, 247, 255}
	chDisk = color.RGBA{224, 175, 104, 255}
)

func renderLines(title, caption string, series []lineSeries, from, to time.Time) ([]byte, error) {
	const W, H = 960, 400
	const ml, mr, mt, mb = 74, 20, 48, 52
	n := 0
	for _, s := range series {
		n = max(n, len(s.Vals))
	}
	if n < 2 {
		return nil, fmt.Errorf("sin datos")
	}
	have := false
	for _, s := range series {
		for _, v := range s.Vals {
			if !math.IsNaN(v) {
				have = true
			}
		}
	}
	if !have {
		return nil, fmt.Errorf("sin datos")
	}
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	fillRect(img, 0, 0, W, H, chBG)
	pw, ph := W-ml-mr, H-mt-mb

	drawText(img, ml, 22, title, chText)
	drawText(img, ml+1, 22, title, chText)
	x := ml + textW(title) + 24
	for _, s := range series {
		fillRect(img, x, 13, x+9, 22, s.Col)
		x = drawText(img, x+14, 22, s.Name, chDim) + 14
	}
	if caption != "" {
		drawText(img, ml, 40, caption, chDim)
	}
	for i := 0; i <= 4; i++ {
		y := mt + ph - ph*i/4
		for xx := ml; xx < ml+pw; xx++ {
			img.Set(xx, y, chGrid)
		}
		lbl := fmt.Sprintf("%d %%", 25*i)
		drawText(img, ml-8-textW(lbl), y+4, lbl, chDim)
	}
	px := func(i, n int) int { return ml + i*pw/max(1, n-1) }
	py := func(v float64) int { return mt + ph - int(math.Max(0, math.Min(100, v))/100*float64(ph)) }
	for _, s := range series {
		px0, py0, prev := 0, 0, false
		for i, v := range s.Vals {
			if math.IsNaN(v) {
				prev = false
				continue
			}
			x, y := px(i, len(s.Vals)), py(v)
			if prev {
				line(img, px0, py0, x, y, s.Col)
			} else {
				img.Set(x, y, s.Col)
			}
			px0, py0, prev = x, y, true
		}
	}
	for xx := ml; xx <= ml+pw; xx++ {
		img.Set(xx, mt+ph, chFrame)
	}
	for yy := mt; yy <= mt+ph; yy++ {
		img.Set(ml, yy, chFrame)
	}
	layout := "15:04"
	if to.Sub(from) > 30*time.Hour {
		layout = "02/01 15:04"
	}
	label := func(t time.Time, cx int) {
		s := t.Format(layout)
		xx := min(max(cx-textW(s)/2, 2), W-textW(s)-2)
		drawText(img, xx, mt+ph+18, s, chDim)
	}
	label(from, ml)
	label(from.Add(to.Sub(from)/2), ml+pw/2)
	label(to, ml+pw)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// line traza un segmento de 2 px de grosor (Bresenham).
func line(img *image.RGBA, x0, y0, x1, y1 int, c color.Color) {
	dx, dy := abs(x1-x0), -abs(y1-y0)
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	err := dx + dy
	for {
		img.Set(x0, y0, c)
		img.Set(x0, y0+1, c)
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			err += dx
			y0 += sy
		}
	}
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}
