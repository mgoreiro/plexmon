// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		latest, cur string
		want        bool
	}{
		{"v0.4.2", "0.4.1", true}, {"v0.4.1", "0.4.1", false}, {"v0.4.0", "0.4.1", false},
		{"v0.10.0", "0.9.9", true}, {"v1.0.0", "0.99.0", true},
		{"v0.4.0", "0.4.0-rc1", true}, {"v0.5.0-rc1", "0.4.1", false}, {"basura", "0.4.1", false},
	} {
		if got := newerVersion(c.latest, c.cur); got != c.want {
			t.Errorf("newerVersion(%q,%q)=%v, quiero %v", c.latest, c.cur, got, c.want)
		}
	}
}

// fakeRelease monta un servidor con la release v9.9.9 de esta plataforma.
func fakeRelease(t *testing.T, bin []byte, badSum bool) {
	t.Helper()
	name := fmt.Sprintf("plexmon-v9.9.9-%s-%s", runtime.GOOS, runtime.GOARCH)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	_ = tw.WriteHeader(&tar.Header{Name: name + "/plexmon", Mode: 0o755, Size: int64(len(bin)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(bin)
	tw.Close()
	zw.Close()
	sum := sha256.Sum256(buf.Bytes())
	hexsum := hex.EncodeToString(sum[:])
	if badSum {
		hexsum = strings.Repeat("0", 64)
	}
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/"+updateRepo+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":"v9.9.9","assets":[{"name":"%s.tar.gz","browser_download_url":"%s/dl/%s.tar.gz"},{"name":"SHA256SUMS","browser_download_url":"%s/dl/SHA256SUMS"}]}`,
			name, srv.URL, name, srv.URL)
	})
	mux.HandleFunc("/dl/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  %s.tar.gz\n", hexsum, name)
	})
	mux.HandleFunc("/dl/"+name+".tar.gz", func(w http.ResponseWriter, r *http.Request) { w.Write(buf.Bytes()) })
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	oldAPI, oldPfx, oldMin, oldExe := updateAPI, updateURLPrefix, minBinSize, updateExe
	updateAPI, updateURLPrefix, minBinSize = srv.URL, srv.URL+"/dl/", 10
	t.Cleanup(func() { updateAPI, updateURLPrefix, minBinSize, updateExe = oldAPI, oldPfx, oldMin, oldExe })
}

func TestUpdateInstalls(t *testing.T) {
	bin := bytes.Repeat([]byte("NUEVO"), 100)
	fakeRelease(t, bin, false)
	exe := filepath.Join(t.TempDir(), "plexmon")
	os.WriteFile(exe, []byte("viejo"), 0o755)
	updateExe = func() (string, error) { return exe, nil }

	rel, err := checkUpdate()
	if err != nil || rel.Tag != "v9.9.9" || !newerVersion(rel.Tag, version) {
		t.Fatalf("checkUpdate: %v %+v", err, rel)
	}
	got, err := fetchBinary(rel)
	if err != nil || !bytes.Equal(got, bin) {
		t.Fatalf("fetchBinary: %v", err)
	}
	msg, err := installUpdate(got, rel.Tag, t.TempDir())
	if err != nil || !strings.Contains(msg, "9.9.9") {
		t.Fatalf("installUpdate: %q %v", msg, err)
	}
	if b, _ := os.ReadFile(exe); !bytes.Equal(b, bin) {
		t.Error("el ejecutable no se ha sustituido")
	}
	if _, err := os.Stat(exe + ".new"); err == nil {
		t.Error("quedó el fichero temporal .new")
	}
}

func TestUpdateRejectsBadChecksum(t *testing.T) {
	fakeRelease(t, bytes.Repeat([]byte("X"), 100), true)
	rel, err := checkUpdate()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fetchBinary(rel); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("debía rechazar la suma: %v", err)
	}
}

func TestUpdateRejectsForeignURL(t *testing.T) {
	updateURLPrefix = "https://github.com/" + updateRepo + "/releases/download/"
	if _, err := updateGet("https://evil.example/x", 10); err == nil {
		t.Error("aceptó una URL fuera de la release")
	}
}

func TestUpdateNeedsSudoKeepsVerifiedCopy(t *testing.T) {
	dir := t.TempDir()
	updateExe = func() (string, error) { return filepath.Join(dir, "no", "existe", "plexmon"), nil }
	defer func() { updateExe = os.Executable }()
	// Ruta inexistente: error normal (no de permisos), sin copia de respaldo.
	if _, err := installUpdate([]byte("x"), "v9.9.9", filepath.Join(dir, "alt")); err == nil {
		t.Fatal("debía fallar")
	}
	var ns *needSudoError
	e := &needSudoError{alt: "/tmp/p", exe: "/usr/local/bin/plexmon"}
	if !errors.As(error(e), &ns) || !strings.Contains(e.Error(), "sudo install -m 755 /tmp/p /usr/local/bin/plexmon") {
		t.Errorf("mensaje: %s", e.Error())
	}
}

func TestUpdateDialogFlow(t *testing.T) {
	isolate(t)
	bin := bytes.Repeat([]byte("NUEVO"), 100)
	fakeRelease(t, bin, false)
	exe := filepath.Join(t.TempDir(), "plexmon")
	os.WriteFile(exe, []byte("viejo"), 0o755)
	updateExe = func() (string, error) { return exe, nil }

	a, s := newTestApp(t, Config{})
	a.onKey(tcell.NewEventKey(tcell.KeyCtrlU, 0, 0))
	if !a.dlg || a.dlgKind != dlgUpdate || a.upd == nil {
		t.Fatal("Ctrl-U no abre el diálogo")
	}
	a.draw()
	typeStr(a, "b")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !(a.upd.installed) {
		if ev := s.PollEvent(); ev != nil {
			if ue, ok := ev.(*updateEvent); ok {
				a.onUpdateEvent(ue)
			}
		}
	}
	if !a.upd.installed || !a.upd.ok {
		t.Fatalf("no se instaló: %+v", a.upd)
	}
	a.draw()
	if b, _ := os.ReadFile(exe); !bytes.Equal(b, bin) {
		t.Error("ejecutable sin actualizar")
	}
	typed := a.upd.latest
	if typed != "v9.9.9" {
		t.Errorf("versión instalada = %q", typed)
	}
	typeStr(a, "t") // reabrir la TUI con el binario nuevo
	if !a.reexec || !a.quit {
		t.Error("T no pide reabrir la TUI")
	}
	a.reexec, a.quit = false, false
	press(a, tcell.KeyEsc)
	if a.dlg || a.upd != nil {
		t.Error("Esc no cierra")
	}
}
