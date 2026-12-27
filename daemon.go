// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"log"
	"os"
	"os/signal"
	"syscall"
)

// runDaemon sondea los servicios sin interfaz y guarda el tráfico por minutos en disco.
// Pensado para ejecutarse bajo systemd o launchd; escribe el registro en stderr.
func runDaemon(cfg Config, srcs []Source) error {
	dir := dataDirFor(cfg.DataDir, true)
	rec, err := NewRecorder(dir, cfg.Retention)
	if err != nil {
		return err
	}
	log.SetFlags(log.LstdFlags)
	log.Printf("plexmon %s daemon: historial en %s (retención %d días), intervalo %s, %d servicio(s)",
		version, dir, cfg.Retention, cfg.Interval, len(srcs))
	if cfg.ConfigFile != "" {
		log.Printf("configuración: %s", cfg.ConfigFile)
	}

	ch := make(chan Snapshot, 8)
	stop := make(chan struct{})
	defer close(stop)
	for _, s := range srcs {
		go runPoller(s, cfg.Interval, ch, nil, stop)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)

	trs := map[string]*Traffic{}
	lastErr := map[string]string{}
	for {
		select {
		case sn := <-ch:
			tr := trs[sn.Svc]
			if tr == nil {
				tr = NewTraffic()
				trs[sn.Svc] = tr
			}
			tr.ingest(sn)
			if sn.Err != lastErr[sn.Svc] { // solo se registran los cambios de estado
				if sn.Err == "" {
					log.Printf("%s: conectado", sn.Svc)
				} else {
					log.Printf("%s: %s", sn.Svc, sn.Err)
				}
				lastErr[sn.Svc] = sn.Err
			}
			if n, err := rec.Record(sn.Svc, tr, len(sn.Sessions), false); err != nil {
				log.Printf("error al escribir el historial: %v", err)
			} else if n > 0 {
				log.Printf("%s: %d minuto(s) guardados", sn.Svc, n)
			}
		case s := <-sig:
			log.Printf("señal %v: guardando el minuto en curso y saliendo", s)
			for svc, tr := range trs {
				if _, err := rec.Record(svc, tr, 0, true); err != nil {
					log.Printf("error al escribir el historial: %v", err)
				}
			}
			return nil
		}
	}
}
