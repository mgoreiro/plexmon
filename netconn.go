// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// rawConn: conexión establecida cuyo puerto local es el de Plex.
type rawConn struct {
	Local, Remote string
	IP, Port      string
	Tx, Rx        int64 // bytes (Linux con ss -i; macOS con netstat -b)
	HasBytes      bool
}

var (
	reSent = regexp.MustCompile(`bytes_sent:(\d+)`)
	reRecv = regexp.MustCompile(`bytes_received:(\d+)`)
)

// listConns devuelve las conexiones TCP establecidas al puerto dado, sin necesitar root.
//   - Linux: `ss -tin` (incluye contadores de bytes por socket); si falta, netstat.
//   - macOS: `netstat -anb -p tcp` (con bytes por socket); si no lo admite, `netstat -an -p tcp`.
func listConns(port int) ([]rawConn, error) {
	if runtime.GOOS == "linux" {
		out, err := exec.Command("ss", "-Htin", "state", "established",
			fmt.Sprintf("( sport = :%d )", port)).Output()
		if err == nil {
			return parseSS(string(out), port), nil
		}
	}
	var out []byte
	var err error
	switch runtime.GOOS {
	case "darwin", "freebsd", "openbsd", "netbsd":
		if runtime.GOOS == "darwin" {
			if o, e := exec.Command("netstat", "-anb", "-p", "tcp").Output(); e == nil {
				return parseNetstat(string(o), port, true), nil
			}
		}
		out, err = exec.Command("netstat", "-an", "-p", "tcp").Output()
	case "windows":
		out, err = exec.Command("netstat", "-ano", "-p", "TCP").Output()
	default:
		out, err = exec.Command("netstat", "-tn").Output()
	}
	if err != nil {
		return nil, fmt.Errorf("no se pudo ejecutar netstat/ss: %w", err)
	}
	return parseNetstat(string(out), port, runtime.GOOS != "linux" && runtime.GOOS != "windows"), nil
}

// splitAddr separa ip y puerto. En BSD/macOS el separador es el último '.'.
func splitAddr(a string, dot bool) (ip, port string) {
	sep := strings.LastIndexByte(a, ':')
	if dot {
		sep = strings.LastIndexByte(a, '.')
	}
	if sep < 0 {
		return a, ""
	}
	return cleanIP(a[:sep]), a[sep+1:]
}

func parseNetstat(out string, port int, dot bool) []rawConn {
	var res []rawConn
	want := strconv.Itoa(port)
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Fields(ln)
		st := -1
		for i, s := range f {
			if s == "ESTABLISHED" {
				st = i
				break
			}
		}
		if st < 2 {
			continue
		}
		_, lp := splitAddr(f[st-2], dot)
		if lp != want {
			continue
		}
		ip, rp := splitAddr(f[st-1], dot)
		rc := rawConn{Local: f[st-2], Remote: f[st-1], IP: ip, Port: rp}
		// macOS con -b: tras el estado vienen rxbytes y txbytes (desde el punto de vista de
		// este host: txbytes es lo enviado al cliente).
		if len(f) >= st+3 {
			rx, e1 := strconv.ParseInt(f[st+1], 10, 64)
			tx, e2 := strconv.ParseInt(f[st+2], 10, 64)
			if e1 == nil && e2 == nil {
				rc.Rx, rc.Tx, rc.HasBytes = rx, tx, true
			}
		}
		res = append(res, rc)
	}
	return res
}

func parseSS(out string, port int) []rawConn {
	var res []rawConn
	want := strconv.Itoa(port)
	for _, ln := range strings.Split(out, "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		if ln[0] == ' ' || ln[0] == '\t' { // línea de detalle de la anterior
			if len(res) == 0 {
				continue
			}
			c := &res[len(res)-1]
			if m := reSent.FindStringSubmatch(ln); m != nil {
				c.Tx, _ = strconv.ParseInt(m[1], 10, 64)
				c.HasBytes = true
			}
			if m := reRecv.FindStringSubmatch(ln); m != nil {
				c.Rx, _ = strconv.ParseInt(m[1], 10, 64)
			}
			continue
		}
		f := strings.Fields(ln)
		if len(f) < 2 {
			continue
		}
		local, remote := f[len(f)-2], f[len(f)-1]
		_, lp := splitAddr(local, false)
		if lp != want {
			continue
		}
		ip, rp := splitAddr(remote, false)
		res = append(res, rawConn{Local: local, Remote: remote, IP: ip, Port: rp})
	}
	return res
}
