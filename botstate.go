// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

const botStateFile = "bot-state.json"

// BotMeta: datos de solo lectura que el bot muestra en «Configuración» (nunca credenciales).
type BotMeta struct {
	Version    string
	Interval   time.Duration
	Retention  int
	DataDir    string
	ConfigFile string
	NaviURL    string
	Started    time.Time
}

// botState es lo que el bot guarda en el directorio de datos (escribible por el daemon, a diferencia de
// /etc/plexmon): la programación editada desde Telegram prevalece sobre la de plexmon.json.
type botState struct {
	Reports  *[]ReportSpec `json:"reports,omitempty"`
	Paused   bool          `json:"paused,omitempty"`
	Notify   *NotifyCfg    `json:"notify,omitempty"`
	Notified string        `json:"notified_version,omitempty"`
	Updated  time.Time     `json:"updated"`
}

const maxReports = 20

// LoadState lee bot-state.json. Una programación guardada sustituye a la de plexmon.json.
func (b *Bot) LoadState(dir string) {
	b.stateDir = dir
	raw, err := os.ReadFile(filepath.Join(dir, botStateFile))
	if err != nil {
		return
	}
	var st botState
	if err := json.Unmarshal(raw, &st); err != nil {
		log.Printf("telegram: %s ilegible, se ignora: %v", botStateFile, err)
		return
	}
	b.smu.Lock()
	b.paused = st.Paused
	if st.Notify != nil {
		b.notify = *st.Notify
	}
	b.notified = st.Notified
	b.smu.Unlock()
	if st.Reports != nil {
		if err := b.applyReports(*st.Reports, false); err != nil {
			log.Printf("telegram: programación guardada no válida, se usa plexmon.json: %v", err)
			return
		}
		b.smu.Lock()
		b.override = true
		b.smu.Unlock()
	}
}

func (b *Bot) saveState(withReports bool) error {
	if b.stateDir == "" {
		return nil
	}
	b.smu.Lock()
	st := botState{Paused: b.paused, Updated: time.Now(), Notified: b.notified}
	if b.notify != b.fileNotify {
		n := b.notify
		st.Notify = &n
	}
	if withReports {
		r := append([]ReportSpec{}, b.reports...)
		st.Reports = &r
	}
	b.smu.Unlock()
	if !withReports { // conservar una programación ya guardada
		if raw, err := os.ReadFile(filepath.Join(b.stateDir, botStateFile)); err == nil {
			var old botState
			if json.Unmarshal(raw, &old) == nil {
				st.Reports = old.Reports
			}
		}
	}
	out, _ := json.MarshalIndent(st, "", "  ")
	tmp, err := os.CreateTemp(b.stateDir, ".bot-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_ = tmp.Chmod(0o600)
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(b.stateDir, botStateFile))
}

// applyReports valida y sustituye la programación y avisa al planificador.
func (b *Bot) applyReports(rs []ReportSpec, persist bool) error {
	if len(rs) > maxReports {
		return fmt.Errorf("demasiados informes (máx. %d)", maxReports)
	}
	var sc []schedule
	for _, r := range rs {
		s, err := parseSchedule(r)
		if err != nil {
			return err
		}
		sc = append(sc, s)
	}
	b.smu.Lock()
	b.reports = append([]ReportSpec{}, rs...)
	b.sched = sc
	b.smu.Unlock()
	select {
	case b.reload <- struct{}{}:
	default:
	}
	if persist {
		if err := b.saveState(true); err != nil {
			return fmt.Errorf("aplicado, pero no se pudo guardar: %v", err)
		}
		b.smu.Lock()
		b.override = true
		b.smu.Unlock()
	}
	return nil
}

func (b *Bot) setPaused(p bool) error {
	b.smu.Lock()
	b.paused = p
	b.smu.Unlock()
	select {
	case b.reload <- struct{}{}:
	default:
	}
	return b.saveState(false)
}

// resetReports vuelve a la programación de plexmon.json (borra la guardada por el bot).
func (b *Bot) resetReports(orig []ReportSpec) error {
	if b.stateDir != "" {
		if err := os.Remove(filepath.Join(b.stateDir, botStateFile)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := b.applyReports(orig, false); err != nil {
		return err
	}
	b.smu.Lock()
	b.override, b.paused = false, false
	b.notify = b.fileNotify
	b.smu.Unlock()
	return nil
}

func (b *Bot) snapshotSched() (sc []schedule, rs []ReportSpec, paused bool) {
	b.smu.Lock()
	defer b.smu.Unlock()
	return append([]schedule{}, b.sched...), append([]ReportSpec{}, b.reports...), b.paused
}

// schedule es el planificador: dispara cada informe a su hora y se reconfigura al recibir `reload`.
func (b *Bot) schedule(stop <-chan struct{}) {
	var next []time.Time
	rebuild := true
	for {
		sc, _, paused := b.snapshotSched()
		now := time.Now()
		if rebuild || len(next) != len(sc) {
			next = make([]time.Time, len(sc))
			for i, s := range sc {
				next[i] = s.next(now)
			}
			rebuild = false
		}
		var wait <-chan time.Time
		var timer *time.Timer
		if !paused && len(sc) > 0 {
			earliest := next[0]
			for _, t := range next {
				if t.Before(earliest) {
					earliest = t
				}
			}
			timer = time.NewTimer(max(0, time.Until(earliest)))
			wait = timer.C
		}
		select {
		case <-stop:
			if timer != nil {
				timer.Stop()
			}
			return
		case <-b.reload:
			if timer != nil {
				timer.Stop()
			}
			rebuild = true
		case <-wait:
			now = time.Now()
			for i, s := range sc {
				if now.Before(next[i]) {
					continue
				}
				next[i] = s.next(now)
				b.runReport(s, now)
			}
		}
	}
}
