// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"math"
	"time"
)

// DemoSource genera datos sintéticos para probar la interfaz sin un servidor Plex.
type DemoSource struct {
	sess   []demoSess
	lastAt int64
	start  time.Time
}

type demoSess struct {
	user, title, player, platform, ip, mode string
	local                                   bool
	kbps                                    float64
	dur                                     int64
	off0                                    int64
	port                                    string
}

func NewDemoSource() *DemoSource {
	return &DemoSource{start: time.Now(), sess: []demoSess{
		{"ana", "The Mandalorian S02E05 The Jedi", "Salón TV", "Android TV", "192.168.1.41", "Directo", true, 18000, 3000000, 900000, "51822"},
		{"luis", "Oppenheimer (2023)", "iPhone de Luis", "iOS", "88.12.45.201", "Transcode", false, 8000, 10800000, 4200000, "40311"},
		{"marta", "Dune: Part Two (2024)", "Chrome", "Chrome", "192.168.1.77", "Dir.Stream", true, 24000, 9960000, 600000, "60007"},
		{"pablo", "Pink Floyd - Time", "Plexamp", "Android", "81.33.9.14", "Directo", false, 900, 413000, 120000, "44120"},
	}}
}

func (d *DemoSource) rate(sec int64, i int, s demoSess) float64 {
	active := i == 0 || math.Sin(float64(sec)/90+float64(i)*2) > -0.6
	if !active {
		return 0
	}
	return s.kbps * 125 * (0.75 + 0.25*math.Sin(float64(sec)/13+float64(i)*1.7))
}

func (d *DemoSource) Poll() Snapshot {
	now := time.Now()
	nowS := now.Unix()
	sn := Snapshot{Svc: "plex", BWSrc: "stats", At: now, Online: true, Latency: 9 * time.Millisecond,
		Name: "Plex-Demo", Version: "1.40.0.demo"}

	from := d.lastAt + 1
	if d.lastAt == 0 {
		from = nowS - 240
	}
	for s := from; s <= nowS; s++ {
		for i, ds := range d.sess {
			b := int64(d.rate(s, i, ds))
			if b > 0 {
				sn.BW = append(sn.BW, BWPoint{At: s, Lan: ds.local, Bytes: b})
			}
		}
	}
	d.lastAt = nowS

	el := now.Sub(d.start).Milliseconds()
	for i, ds := range d.sess {
		r := d.rate(nowS, i, ds)
		st := "playing"
		if r == 0 {
			st = "paused"
		}
		sn.Sessions = append(sn.Sessions, Session{
			Svc: "plex", ID: fmt.Sprint(i), User: ds.user, Title: ds.title, Player: ds.player,
			Platform: ds.platform, Address: ds.ip, State: st, Mode: ds.mode, Local: ds.local,
			Kbps: int(r / 125), Offset: ds.off0 + el, Duration: ds.dur,
		})
		sn.Conns = append(sn.Conns, ConnInfo{Svc: "plex", Key: ds.ip + ds.port, IP: ds.ip, Port: ds.port,
			LAN: ds.local, Tx: r, Rx: r / 400, HasRates: true})
	}
	sn.Conns = append(sn.Conns,
		ConnInfo{Svc: "plex", Key: "w1", IP: "192.168.1.10", Port: "49812", LAN: true, Tx: 2100, Rx: 600, HasRates: true},
		ConnInfo{Svc: "plex", Key: "w2", IP: "127.0.0.1", Port: "55001", LAN: true, Tx: 300, Rx: 120, HasRates: true})
	return sn
}

// DemoNavidrome simula Navidrome (dos oyentes, uno en LAN y otro remoto).
type DemoNavidrome struct{ lastAt int64 }

func NewDemoNavidrome() *DemoNavidrome { return &DemoNavidrome{} }

func (d *DemoNavidrome) rate(sec int64, i int, kbps float64) float64 {
	if i > 0 && math.Sin(float64(sec)/120+float64(i)*3) < -0.5 {
		return 0
	}
	return kbps * 125 * (0.85 + 0.15*math.Sin(float64(sec)/9+float64(i)))
}

func (d *DemoNavidrome) Poll() Snapshot {
	now := time.Now()
	ns := now.Unix()
	sn := Snapshot{Svc: "navidrome", At: now, Online: true, Latency: 4 * time.Millisecond,
		Name: "Navidrome", Version: "0.53.3 demo", BWExplicit: true, BWSrc: "conexiones"}
	listeners := []struct {
		user, title, player, ip, port string
		kbps                          float64
		lan                           bool
	}{
		{"marta", "Pink Floyd - Time", "Feishin", "192.168.1.77", "52011", 320, true},
		{"pablo", "Daft Punk - Veridis Quest", "Substreamer", "81.33.9.14", "44871", 256, false},
	}
	from := d.lastAt + 1
	if d.lastAt == 0 {
		from = ns - 240
	}
	for s := from; s <= ns; s++ {
		for i, l := range listeners {
			if b := int64(d.rate(s, i, l.kbps)); b > 0 {
				sn.BW = append(sn.BW, BWPoint{At: s, Lan: l.lan, Bytes: b})
			}
		}
	}
	d.lastAt = ns
	for i, l := range listeners {
		r := d.rate(ns, i, l.kbps)
		if r == 0 {
			continue
		}
		sn.Sessions = append(sn.Sessions, Session{Svc: "navidrome", ID: fmt.Sprint(i), User: l.user,
			Title: l.title, Player: l.player, State: "playing", Mode: "Directo", Kbps: int(r / 125)})
		sn.Conns = append(sn.Conns, ConnInfo{Svc: "navidrome", Key: "n" + l.port, IP: l.ip, Port: l.port,
			LAN: l.lan, Tx: r, Rx: r / 500, HasRates: true})
	}
	return sn
}
