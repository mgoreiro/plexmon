// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ---- Modelo de datos ----

type Session struct {
	Svc      string // plex | navidrome
	ID       string
	User     string
	Title    string
	Player   string
	Product  string
	Platform string
	Address  string
	State    string // playing | paused | buffering
	Mode     string // Directo | Dir.Stream | Transcode
	Local    bool
	Kbps     int
	Offset   int64 // ms
	Duration int64 // ms
}

func (s Session) Progress() float64 {
	if s.Duration <= 0 {
		return 0
	}
	p := float64(s.Offset) / float64(s.Duration)
	if p < 0 {
		return 0
	}
	if p > 1 {
		return 1
	}
	return p
}

// BWPoint: bytes transferidos en un segundo (/statistics/bandwidth).
type BWPoint struct {
	At    int64
	Lan   bool
	Bytes int64
}

// ConnInfo: conexión TCP establecida contra el puerto de Plex.
type ConnInfo struct {
	Svc      string
	Key      string
	IP       string
	Port     string
	LAN      bool
	Tx, Rx   float64 // bytes/s (solo si HasRates)
	HasRates bool
}

type Snapshot struct {
	Svc      string // plex | navidrome
	At       time.Time
	Online   bool
	Err      string
	Latency  time.Duration
	Name     string
	Version  string
	Sessions []Session
	Conns    []ConnInfo
	ConnsErr string
	BW       []BWPoint
	// BWExplicit: la fuente ya calcula el tráfico (sin BW = 0), no estimar por sesiones.
	BWExplicit bool
	BWSrc      string // origen del tráfico: stats | conexiones | estimado
}

type Source interface{ Poll() Snapshot }

// ---- Cliente HTTP ----

type Client struct {
	base  string
	token string
	hc    *http.Client
}

type httpError struct{ code int }

func (e *httpError) Error() string {
	if e.code == 401 {
		return "401: falta token (PLEX_TOKEN)"
	}
	return fmt.Sprintf("HTTP %d", e.code)
}

func NewClient(base, token string) *Client {
	return &Client{
		base:  strings.TrimRight(base, "/"),
		token: token,
		hc:    &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *Client) get(path string, q url.Values, out any) error {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Plex-Product", "PlexMon")
	req.Header.Set("X-Plex-Client-Identifier", "plexmon-tui")
	if c.token != "" {
		req.Header.Set("X-Plex-Token", c.token) // en cabecera, nunca en la URL
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &httpError{resp.StatusCode}
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

func errText(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "tiempo de espera agotado"
	}
	s := err.Error()
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

// ---- Fuente real: API de Plex + conexiones del SO ----

type PlexSource struct {
	c    *Client
	port int
	ct   connTracker
}

type connPrev struct {
	tx, rx int64
	at     time.Time
}

func NewPlexSource(base, token string, port int) *PlexSource {
	return &PlexSource{c: NewClient(base, token), port: port, ct: connTracker{prev: map[string]connPrev{}}}
}

type rawMeta struct {
	Title            string `json:"title"`
	GrandparentTitle string `json:"grandparentTitle"`
	Type             string `json:"type"`
	Year             int    `json:"year"`
	ParentIndex      int    `json:"parentIndex"`
	Index            int    `json:"index"`
	ViewOffset       int64  `json:"viewOffset"`
	Duration         int64  `json:"duration"`
	User             struct {
		Title string `json:"title"`
	} `json:"User"`
	Player struct {
		Address             string `json:"address"`
		RemotePublicAddress string `json:"remotePublicAddress"`
		Product             string `json:"product"`
		Platform            string `json:"platform"`
		Title               string `json:"title"`
		State               string `json:"state"`
		Local               bool   `json:"local"`
	} `json:"Player"`
	Session struct {
		ID        string `json:"id"`
		Bandwidth int    `json:"bandwidth"`
		Location  string `json:"location"`
	} `json:"Session"`
	TranscodeSession *struct {
		VideoDecision string `json:"videoDecision"`
		AudioDecision string `json:"audioDecision"`
	} `json:"TranscodeSession"`
	Media []struct {
		Bitrate int `json:"bitrate"`
		Part    []struct {
			Decision string `json:"decision"`
		} `json:"Part"`
	} `json:"Media"`
}

func (m rawMeta) toSession() Session {
	title := m.Title
	switch m.Type {
	case "episode":
		title = fmt.Sprintf("%s S%02dE%02d %s", m.GrandparentTitle, m.ParentIndex, m.Index, m.Title)
	case "track":
		title = m.GrandparentTitle + " - " + m.Title
	case "movie":
		if m.Year > 0 {
			title = fmt.Sprintf("%s (%d)", m.Title, m.Year)
		}
	}
	mode := "Directo"
	if m.TranscodeSession != nil && (m.TranscodeSession.VideoDecision == "transcode" || m.TranscodeSession.AudioDecision == "transcode") {
		mode = "Transcode"
	} else if len(m.Media) > 0 && len(m.Media[0].Part) > 0 {
		switch m.Media[0].Part[0].Decision {
		case "transcode":
			mode = "Transcode"
		case "copy", "directstream":
			mode = "Dir.Stream"
		}
	}
	kbps := m.Session.Bandwidth
	if kbps <= 0 && len(m.Media) > 0 {
		kbps = m.Media[0].Bitrate
	}
	addr := m.Player.Address
	if !m.Player.Local && m.Player.RemotePublicAddress != "" {
		addr = m.Player.RemotePublicAddress
	}
	name := m.Player.Title
	if name == "" {
		name = m.Player.Product
	}
	local := m.Player.Local || m.Session.Location == "lan"
	return Session{
		ID: m.Session.ID, User: m.User.Title, Title: title, Player: name,
		Product: m.Player.Product, Platform: m.Player.Platform,
		Address: cleanIP(addr), State: m.Player.State, Mode: mode, Local: local,
		Kbps: kbps, Offset: m.ViewOffset, Duration: m.Duration,
	}
}

func (p *PlexSource) Poll() Snapshot {
	sn := Snapshot{Svc: "plex", At: time.Now()}

	// Conexiones TCP del sistema operativo (independiente de la API).
	if raw, err := listConns(p.port); err != nil {
		sn.ConnsErr = errText(err)
	} else {
		sn.Conns = p.ct.rates(raw, sn.At, "plex")
	}

	t0 := time.Now()
	var root struct {
		MC struct {
			Name    string `json:"friendlyName"`
			Version string `json:"version"`
		} `json:"MediaContainer"`
	}
	if err := p.c.get("/", nil, &root); err != nil {
		sn.Err = errText(err)
		return sn
	}
	sn.Online = true
	sn.Latency = time.Since(t0)
	sn.Name, sn.Version = root.MC.Name, root.MC.Version

	var ss struct {
		MC struct {
			Metadata []rawMeta `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := p.c.get("/status/sessions", nil, &ss); err != nil {
		sn.Err = "sesiones: " + errText(err)
	} else {
		for _, m := range ss.MC.Metadata {
			ss := m.toSession()
			ss.Svc = "plex"
			sn.Sessions = append(sn.Sessions, ss)
		}
	}

	var bw struct {
		MC struct {
			Stats []struct {
				At       int64 `json:"at"`
				Lan      bool  `json:"lan"`
				Bytes    int64 `json:"bytes"`
				TimeSpan int   `json:"timespan"`
			} `json:"StatisticsBandwidth"`
		} `json:"MediaContainer"`
	}
	// timespan=6 -> resolución de 1 segundo
	if err := p.c.get("/statistics/bandwidth", url.Values{"timespan": {"6"}}, &bw); err == nil {
		for _, s := range bw.MC.Stats {
			if s.TimeSpan != 0 && s.TimeSpan != 6 {
				continue
			}
			sn.BW = append(sn.BW, BWPoint{At: s.At, Lan: s.Lan, Bytes: s.Bytes})
		}
	}
	sn.BWSrc = "estimado"
	if len(sn.BW) > 0 {
		sn.BWSrc = "stats"
	}
	return sn
}

// connTracker convierte conexiones crudas en ConnInfo calculando tasas por diferencia.
type connTracker struct{ prev map[string]connPrev }

func (p *connTracker) rates(raw []rawConn, now time.Time, svc string) []ConnInfo {
	cur := make(map[string]connPrev, len(raw))
	out := make([]ConnInfo, 0, len(raw))
	for _, r := range raw {
		ci := ConnInfo{Svc: svc, Key: svc + "|" + r.Local + "|" + r.Remote, IP: r.IP, Port: r.Port, LAN: isLAN(r.IP)}
		if r.HasBytes {
			cur[ci.Key] = connPrev{r.Tx, r.Rx, now}
			if pv, ok := p.prev[ci.Key]; ok {
				if dt := now.Sub(pv.at).Seconds(); dt > 0.2 && r.Tx >= pv.tx && r.Rx >= pv.rx {
					ci.Tx = float64(r.Tx-pv.tx) / dt
					ci.Rx = float64(r.Rx-pv.rx) / dt
					ci.HasRates = true
				}
			}
		}
		out = append(out, ci)
	}
	p.prev = cur
	return out
}

func cleanIP(s string) string {
	s = strings.Trim(s, "[]")
	return strings.TrimPrefix(s, "::ffff:")
}

func isLAN(ip string) bool {
	a := net.ParseIP(cleanIP(ip))
	if a == nil {
		return false
	}
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast()
}
