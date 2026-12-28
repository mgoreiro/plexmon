// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"sync/atomic"
	"time"
)

// heartbeat lo actualiza el bucle de la interfaz en cada vuelta; el vigilante comprueba que avanza.
var heartbeat atomic.Int64

func beat() { heartbeat.Store(time.Now().UnixNano()) }

const stallLimit = 8 * time.Second

// stalled indica si el bucle principal lleva más de `limit` sin dar señales de vida.
func stalled(now time.Time, limit time.Duration) bool {
	hb := heartbeat.Load()
	return hb != 0 && now.Sub(time.Unix(0, hb)) > limit
}

func crashLogPath() string {
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "plexmon", "crash.log")
}

// dumpStall escribe el estado de todas las goroutines (para ver dónde está bloqueado) y devuelve el texto.
func dumpStall() string {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "plexmon %s: la interfaz lleva más de %s sin responder (cuelgue)\n\n", version, stallLimit)
	_ = pprof.Lookup("goroutine").WriteTo(&buf, 2)
	if p := crashLogPath(); p != "" && os.MkdirAll(filepath.Dir(p), 0o700) == nil {
		_ = os.WriteFile(p, buf.Bytes(), 0o600)
	}
	return buf.String()
}

// watch vigila el bucle principal; si se cuelga, vuelca el estado, restaura el terminal y sale.
func watch(stop <-chan struct{}, onStall func(dump string)) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	strikes := 0
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			// dos comprobaciones seguidas: al despertar de la suspensión el latido está viejo un instante
			if stalled(time.Now(), stallLimit) {
				strikes++
				if strikes >= 2 {
					onStall(dumpStall())
					return
				}
			} else {
				strikes = 0
			}
		}
	}
}
