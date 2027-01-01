// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import "testing"

func TestParseNetstatMacBytes(t *testing.T) {
	out := `Proto Recv-Q Send-Q  Local Address          Foreign Address        (state)         rxbytes     txbytes
tcp4       0      0  192.168.1.5.32400      85.86.244.255.52888    ESTABLISHED      5200     9876543
tcp4       0      0  127.0.0.1.32400        127.0.0.1.50121        ESTABLISHED         0           0
tcp4       0      0  192.168.1.5.8080       10.0.0.2.1111          ESTABLISHED
`
	got := parseNetstat(out, 32400, true)
	if len(got) != 2 {
		t.Fatalf("conexiones = %d, quiero 2", len(got))
	}
	if !got[0].HasBytes || got[0].Tx != 9876543 || got[0].Rx != 5200 || got[0].IP != "85.86.244.255" {
		t.Errorf("mal: %+v", got[0])
	}
	// Sin columnas de bytes (netstat sin -b) no inventa datos.
	got = parseNetstat("tcp4 0 0 1.2.3.4.32400 5.6.7.8.99 ESTABLISHED\n", 32400, true)
	if len(got) != 1 || got[0].HasBytes {
		t.Errorf("sin bytes: %+v", got)
	}
}
