// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestParseProcStat(t *testing.T) {
	idle, total, ok := parseProcStat("cpu  100 0 50 800 20 5 5 0 0 0\ncpu0 1 1 1 1 1 1 1 0 0 0\n")
	if !ok || idle != 820 || total != 980 {
		t.Errorf("idle=%d total=%d ok=%v", idle, total, ok)
	}
	if _, _, ok := parseProcStat("basura"); ok {
		t.Error("aceptó basura")
	}
}

func TestParseMeminfo(t *testing.T) {
	total, used, ok := parseMeminfo("MemTotal:       16000000 kB\nMemFree:         1000000 kB\nMemAvailable:    6000000 kB\nBuffers: 1 kB\n")
	if !ok || total != 16000000*1024 || used != 10000000*1024 {
		t.Errorf("total=%d used=%d", total, used)
	}
	// Sin MemAvailable se estima con libre + buffers + caché.
	_, used, _ = parseMeminfo("MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 100 kB\nCached: 300 kB\n")
	if used != 500*1024 {
		t.Errorf("sin MemAvailable: used=%d", used)
	}
}

func TestParseVMStat(t *testing.T) {
	out := `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                               12345.
Pages active:                            100000.
Pages inactive:                           90000.
Pages wired down:                         50000.
Pages occupied by compressor:             10000.
`
	used, ok := parseVMStat(out)
	if !ok || used != 160000*16384 {
		t.Errorf("used=%d ok=%v", used, ok)
	}
	if _, ok := parseVMStat("nada"); ok {
		t.Error("aceptó basura")
	}
}

func TestParseTopCPU(t *testing.T) {
	out := "Processes: 400\nCPU usage: 60.0% user, 30.0% sys, 10.0% idle\nfoo\nCPU usage: 5.26% user, 3.10% sys, 91.63% idle \n"
	v, ok := parseTopCPU(out)
	if !ok || math.Abs(v-8.37) > 0.001 {
		t.Errorf("cpu=%v ok=%v (debe usar la última muestra)", v, ok)
	}
	if _, ok := parseTopCPU("sin datos"); ok {
		t.Error("aceptó basura")
	}
}

func TestParseLoad(t *testing.T) {
	for _, in := range []string{"0.52 0.58 0.59 1/400 123", "{ 0.52 0.58 0.59 }", "{ 0,52 0,58 0,59 }"} {
		l, ok := parseLoad(in)
		if !ok || l != [3]float64{0.52, 0.58, 0.59} {
			t.Errorf("%q → %v %v", in, l, ok)
		}
	}
	if _, ok := parseLoad("x"); ok {
		t.Error("aceptó basura")
	}
}

func TestFormatSys(t *testing.T) {
	s := SysStats{CPU: 42.5, HaveCPU: true, Cores: 8, HaveLoad: true, Load: [3]float64{1, 2, 3},
		MemTotal: 16 << 30, MemUsed: 8 << 30, Disks: []DiskUse{{Path: "/srv/<x>", Total: 1 << 40, Used: 1 << 39}}}
	out := formatSys(s)
	for _, w := range []string{"CPU", "42.5%", "8 núcleos", "8.0 GB de 16.0 GB", "50.0%", "512.0 GB de 1.0 TB", "/srv/&lt;x&gt;"} {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q en %s", w, out)
		}
	}
	if !strings.Contains(formatSys(SysStats{Err: "roto"}), "roto") {
		t.Error("no muestra el error")
	}
}

func TestBotRecursos(t *testing.T) {
	f := newFakeTG(t)
	b, _ := testBot(t, f)
	b.Handle(42, "/recursos", time.Now())
	if !strings.Contains(lastText(f), "no disponibles") {
		t.Fatalf("sin monitor: %s", lastText(f))
	}
	b.sys = NewSysMonitor()
	b.sys.mu.Lock()
	b.sys.last, b.sys.have = demoSys(time.Now()), true
	b.sys.mu.Unlock()
	b.Handle(42, "/recursos", time.Now())
	if !strings.Contains(lastText(f), "Recursos del servidor") || !strings.Contains(lastText(f), "RAM") {
		t.Fatalf("/recursos: %s", lastText(f))
	}
	b.HandleCallback(42, 1, "cb", "x", time.Now())
	if !strings.Contains(lastText(f), "Disco") {
		t.Fatalf("botón: %s", lastText(f))
	}
}

func TestSysInTUI(t *testing.T) {
	isolate(t)
	a, s := newTestApp(t, Config{})
	s.SetSize(120, 40)
	a.layout()
	a.onSysEvent(&sysEvent{t: time.Now(), s: demoSys(time.Now())})
	a.draw()
	if txt, _ := a.sysSummary(); !strings.Contains(txt, "CPU") || !strings.Contains(txt, "RAM") || !strings.Contains(txt, "Disco") {
		t.Errorf("resumen: %q", txt)
	}
	a.onKey(tcell.NewEventKey(tcell.KeyCtrlR, 0, 0))
	if !a.dlg || a.dlgKind != dlgSys {
		t.Fatal("Ctrl-R no abre el diálogo")
	}
	a.draw()
	a.dlgKey(tcell.NewEventKey(tcell.KeyEsc, 0, 0))
	if a.dlg {
		t.Error("Esc no cierra")
	}
}

func TestCollectSysRealHost(t *testing.T) {
	m := NewSysMonitor(diskPaths(t.TempDir())...)
	s := m.Sample()
	if s.Cores == 0 {
		t.Error("sin núcleos")
	}
	if s.Err == "" && s.MemTotal == 0 && len(s.Disks) == 0 {
		t.Errorf("sin datos y sin error: %+v", s)
	}
}

func TestParseMountsLinux(t *testing.T) {
	in := `sysfs /sys sysfs rw 0 0
/dev/sda2 / ext4 rw 0 0
tmpfs /run tmpfs rw 0 0
/dev/sdb1 /mnt/Disco\040Externo exfat rw 0 0
nas:/export /mnt/nas nfs4 rw 0 0
overlay /var/lib/docker/overlay2/x/merged overlay rw 0 0
/dev/loop3 /snap/core/1 squashfs ro 0 0
/dev/sda1 /boot/efi vfat rw 0 0
`
	got := parseMountsLinux(in)
	var paths []string
	for _, m := range got {
		paths = append(paths, m.Path)
	}
	want := []string{"/", "/mnt/Disco Externo", "/mnt/nas"}
	if strings.Join(paths, "|") != strings.Join(want, "|") {
		t.Errorf("montajes = %q, quiero %q", paths, want)
	}
}

func TestParseMountsDarwin(t *testing.T) {
	in := `/dev/disk3s1s1 on / (apfs, sealed, local, read-only, journaled)
devfs on /dev (devfs, local, nobrowse)
/dev/disk3s6 on /System/Volumes/VM (apfs, local, noexec, journaled, noatime, nobrowse)
/dev/disk3s5 on /System/Volumes/Data (apfs, local, journaled, nobrowse)
/dev/disk4s2 on /Volumes/Copias TM (hfs, local, journaled)
/dev/disk5s1 on /Volumes/USB (exfat, local, nodev, nosuid, noowners)
//user@nas._smb._tcp.local/Media on /Volumes/Media (smbfs, nodev, nosuid, mounted by user)
map auto_home on /System/Volumes/Data/home (autofs, automounted, nobrowse)
`
	var paths []string
	for _, m := range parseMountsDarwin(in) {
		paths = append(paths, m.Path)
	}
	want := []string{"/", "/Volumes/Copias TM", "/Volumes/USB", "/Volumes/Media"}
	if strings.Join(paths, "|") != strings.Join(want, "|") {
		t.Errorf("montajes = %q, quiero %q", paths, want)
	}
}

func TestProcGroups(t *testing.T) {
	ps := `  101   2.5  204800 /Applications/Plex Media Server.app/Contents/MacOS/Plex Media Server
  102  80.0  102400 /Applications/Plex Media Server.app/Contents/Resources/Plex Transcoder
  103   1.0    5120 /usr/local/bin/plexmon
  104   0.3   51200 /usr/local/bin/navidrome
  105   9.9    1024 /usr/bin/other
`
	got := groupProcs(parsePS(ps))
	if len(got) != 2 || got[0].Name != "Navidrome" || got[1].Name != "Plex" {
		t.Fatalf("grupos: %+v", got)
	}
	p := got[1]
	if p.N != 2 || p.CPU != 82.5 || p.RSS != (204800+102400)*1024 {
		t.Errorf("Plex: %+v", p)
	}
}

func TestParseProcPIDStat(t *testing.T) {
	line := "4242 (Plex Media Serv) S 1 4242 4242 0 -1 4194560 100 0 0 0 1500 500 0 0 20 0 30 0 100 1000000 25000 18446744073709551615"
	comm, ticks, rss, ok := parseProcPIDStat(line)
	if !ok || comm != "Plex Media Serv" || ticks != 2000 || rss != 25000 {
		t.Errorf("comm=%q ticks=%d rss=%d ok=%v", comm, ticks, rss, ok)
	}
	if procGroup(comm) != "Plex" {
		t.Error("el nombre truncado de Linux debe reconocerse como Plex")
	}
	if _, _, _, ok := parseProcPIDStat("basura"); ok {
		t.Error("aceptó basura")
	}
	// nombre con paréntesis
	if c, _, _, ok := parseProcPIDStat("7 (a (b) c) S 1 1 1 0 -1 0 0 0 0 0 1 1 0 0 20 0 1 0 1 1 1 1"); !ok || c != "a (b) c" {
		t.Errorf("nombre con paréntesis: %q %v", c, ok)
	}
}
