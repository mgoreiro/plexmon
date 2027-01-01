// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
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

	switch {
	case cfg.Demo:
	case cfg.NaviURL == "":
		log.Printf("AVISO: Navidrome no está configurado (plexmon.json, NAVIDROME_URL o --navidrome-url): solo se registrará Plex")
	case cfg.NaviUser == "" || cfg.NaviPass == "":
		log.Printf("AVISO: Navidrome sin usuario/contraseña: solo se registrarán sus conexiones TCP")
	}

	ch := make(chan Snapshot, 8)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	order := make([]string, 0, len(srcs))
	for _, s := range srcs {
		order = append(order, svcOf(s))
	}
	store := NewStore(dir, order)

	started := time.Now()
	tgState := "desactivado"
	var bot *Bot
	if cfg.Telegram.Token != "" || len(cfg.Telegram.ChatIDs) > 0 || len(cfg.Telegram.Reports) > 0 {
		var berr error
		if bot, berr = NewBot(cfg.Telegram, store, order); berr != nil {
			tgState = "error: " + berr.Error()
			bot = nil
		} else {
			bot.LoadState(dir)
			bot.meta = BotMeta{Version: version, Interval: cfg.Interval, Retention: cfg.Retention, DataDir: dir, ConfigFile: cfg.ConfigFile, NaviURL: safeURL(cfg.NaviURL), Started: started}
		}
	}
	problems := map[string]string{}
	writeInfo := func(running bool) {
		in := DaemonInfo{PID: os.Getpid(), Running: running, Version: version, Started: started, Updated: time.Now(),
			Services: order, Config: cfg.ConfigFile, Telegram: tgState}
		if bot != nil {
			in.Telegram = bot.Status()
		}
		for svc, p := range problems {
			if p != "" {
				in.Problems = append(in.Problems, svcLabel[svc]+": "+p)
			}
		}
		if err := writeDaemonInfo(dir, in); err != nil {
			log.Printf("no se pudo escribir %s: %v", infoFile, err)
		}
	}
	defer writeInfo(false)
	writeInfo(true)
	infoTick := time.NewTicker(10 * time.Second)
	defer infoTick.Stop()

	resRec := NewResRecorder(dir, cfg.Retention)
	mon := NewSysMonitor(diskPaths(dir)...)
	go mon.Run(15*time.Second, stop, func(s SysStats) {
		err := resRec.Add(s)
		if err != nil {
			log.Printf("error al escribir el historial de recursos: %v", err)
		}
		if bot != nil {
			bot.HistoryResult(err)
			bot.ObserveResources(s)
		}
	})
	if bot != nil {
		bot.sys = mon
		wg.Add(1)
		go func() { defer wg.Done(); bot.Run(stop) }()
	} else if tgState != "desactivado" {
		log.Printf("AVISO: telegram desactivado: %s", tgState)
	}
	for _, s := range srcs {
		go runPoller(s, cfg.Interval, ch, nil, stop)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)

	lastErr := map[string]string{}
	for {
		select {
		case sn := <-ch:
			n, err := store.Ingest(sn, rec)
			if bot != nil {
				bot.Observe(sn)
			}
			if sn.Err != lastErr[sn.Svc] { // solo se registran los cambios de estado
				if sn.Err == "" {
					log.Printf("%s: conectado", sn.Svc)
				} else {
					log.Printf("%s: %s", sn.Svc, sn.Err)
				}
				lastErr[sn.Svc] = sn.Err
				problems[sn.Svc] = sn.Err
			}
			if err != nil {
				log.Printf("error al escribir el historial: %v", err)
			}
			if bot != nil && (err != nil || n > 0) {
				bot.HistoryResult(err)
			}
			if err == nil && n > 0 {
				log.Printf("%s: %d minuto(s) guardados", sn.Svc, n)
			}
		case <-infoTick.C:
			writeInfo(true)
		case s := <-sig:
			log.Printf("señal %v: guardando el minuto en curso y saliendo", s)
			close(stop)
			store.Flush(rec)
			_ = resRec.Flush()
			waited := make(chan struct{})
			go func() { wg.Wait(); close(waited) }()
			select { // getUpdates puede tardar hasta 25 s en volver: no se espera más de 3 s
			case <-waited:
			case <-time.After(3 * time.Second):
			}
			return nil
		}
	}
}
