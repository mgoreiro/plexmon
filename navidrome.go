// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// NavidromeSource monitoriza Navidrome con la API Subsonic (getNowPlaying) y las
// conexiones TCP a su puerto. Sin credenciales solo se ven las conexiones.
type NavidromeSource struct {
	base, user, pass string
	port             int
	c                *Client
	ct               connTracker
	lastAt           time.Time
}

func NewNavidromeSource(base, user, pass string) *NavidromeSource {
	n := &NavidromeSource{base: strings.TrimRight(base, "/"), user: user, pass: pass,
		c: NewClient(base, ""), ct: connTracker{prev: map[string]connPrev{}}, port: 4533}
	if u, err := url.Parse(base); err == nil {
		if p, err := strconv.Atoi(u.Port()); err == nil {
			n.port = p
		} else if u.Scheme == "https" {
			n.port = 443
		} else if u.Scheme == "http" {
			n.port = 80
		}
	}
	return n
}

type subsonicEntry struct {
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album"`
	Duration   int64  `json:"duration"`
	BitRate    int    `json:"bitRate"`
	Username   string `json:"username"`
	MinutesAgo int    `json:"minutesAgo"`
	PlayerName string `json:"playerName"`
	Suffix     string `json:"suffix"`
}

type subsonicResp struct {
	R struct {
		Status        string `json:"status"`
		ServerVersion string `json:"serverVersion"`
		Error         *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		NowPlaying struct {
			Entry []subsonicEntry `json:"entry"`
		} `json:"nowPlaying"`
	} `json:"subsonic-response"`
}

// auth genera los parámetros de autenticación por token (md5(password+salt)); no se envía la contraseña.
func (n *NavidromeSource) auth() url.Values {
	salt := make([]byte, 8)
	_, _ = rand.Read(salt)
	s := hex.EncodeToString(salt)
	sum := md5.Sum([]byte(n.pass + s))
	return url.Values{
		"u": {n.user}, "t": {hex.EncodeToString(sum[:])}, "s": {s},
		"v": {"1.16.1"}, "c": {"plexmon"}, "f": {"json"},
	}
}

func (n *NavidromeSource) Poll() Snapshot {
	now := time.Now()
	sn := Snapshot{Svc: "navidrome", At: now, BWExplicit: true, Name: "Navidrome"}

	var conns []ConnInfo
	if raw, err := listConns(n.port); err != nil {
		sn.ConnsErr = errText(err)
	} else {
		conns = n.ct.rates(raw, now, "navidrome")
		sn.Conns = conns
	}

	if n.user == "" || n.pass == "" {
		sn.Err = "sin credenciales (NAVIDROME_USER / NAVIDROME_PASSWORD)"
	} else {
		t0 := time.Now()
		var resp subsonicResp
		if err := n.c.get("/rest/getNowPlaying", n.auth(), &resp); err != nil {
			sn.Err = errText(err)
		} else if resp.R.Status != "ok" {
			sn.Err = "API: credenciales o petición rechazadas"
			if e := resp.R.Error; e != nil {
				sn.Err = fmt.Sprintf("API %d: %s", e.Code, trunc(e.Message, 50))
			}
		} else {
			sn.Online = true
			sn.Latency = time.Since(t0)
			sn.Version = resp.R.ServerVersion
			for i, e := range resp.R.NowPlaying.Entry {
				title := e.Title
				if e.Artist != "" {
					title = e.Artist + " - " + e.Title
				}
				player := firstNonEmpty(e.PlayerName, "-")
				sn.Sessions = append(sn.Sessions, Session{
					Svc: "navidrome", ID: strconv.Itoa(i), User: e.Username, Title: title,
					Player: player, Product: player, State: "playing", Mode: "Directo",
					Kbps: e.BitRate, Duration: e.Duration * 1000,
					Offset: int64(e.MinutesAgo) * 60000,
				})
			}
		}
	}
	// Con credenciales inválidas seguimos mostrando las conexiones y su tráfico.
	n.traffic(&sn, now)
	n.lastAt = now
	return sn
}

// traffic genera el tráfico por segundo desde la última lectura: con contadores por socket
// (Linux) es exacto; si no, se estima con el bitrate de las reproducciones repartido entre
// las conexiones LAN/WAN abiertas.
func (n *NavidromeSource) traffic(sn *Snapshot, now time.Time) {
	from := n.lastAt.Unix() + 1
	if n.lastAt.IsZero() || from > now.Unix() {
		from = now.Unix()
	}
	var lan, wan float64
	rates, lanC, wanC := false, 0, 0
	for _, c := range sn.Conns {
		if c.LAN {
			lanC++
		} else {
			wanC++
		}
		if c.HasRates {
			rates = true
			if c.LAN {
				lan += c.Tx
			} else {
				wan += c.Tx
			}
		}
	}
	sn.BWSrc = "conexiones"
	if !rates {
		sn.BWSrc = "estimado"
		var est float64
		for _, s := range sn.Sessions {
			if s.Duration == 0 || s.Offset <= s.Duration { // entradas caducadas no cuentan
				est += float64(s.Kbps) * 125
			}
		}
		switch tot := lanC + wanC; {
		case tot == 0:
			lan = est
		default:
			lan, wan = est*float64(lanC)/float64(tot), est*float64(wanC)/float64(tot)
		}
	}
	for s := from; s <= now.Unix(); s++ {
		if lan > 0 {
			sn.BW = append(sn.BW, BWPoint{At: s, Lan: true, Bytes: int64(lan)})
		}
		if wan > 0 {
			sn.BW = append(sn.BW, BWPoint{At: s, Lan: false, Bytes: int64(wan)})
		}
	}
}
