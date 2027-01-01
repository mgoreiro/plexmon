// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Volúmenes montados: se revisan todas las unidades conectadas (discos internos, externos, USB y redes),
// sin los sistemas de ficheros virtuales (proc, tmpfs, overlay...).

type mountPt struct{ Dev, Path, FS string }

// Sistemas de ficheros con datos reales que se vigilan en Linux.
var realFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "f2fs": true,
	"vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "fuseblk": true, "reiserfs": true, "jfs": true,
	"hfsplus": true, "hfs": true, "apfs": true, "msdos": true, "udf": true, "iso9660": true,
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true, "afpfs": true, "9p": true,
}

var skipPrefixes = []string{"/proc", "/sys", "/dev", "/run", "/snap", "/var/lib/docker", "/var/lib/containers",
	"/var/lib/kubelet", "/boot/efi", "/System/Volumes", "/private/var/vm", "/Library/Developer/CoreSimulator"}

func skipMount(path string) bool {
	for _, p := range skipPrefixes {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// unescapeMount deshace los escapes octales de /proc/mounts (\040 = espacio).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parseMountsLinux lee /proc/self/mounts.
func parseMountsLinux(s string) []mountPt {
	var out []mountPt
	for _, ln := range strings.Split(s, "\n") {
		f := strings.Fields(ln)
		if len(f) < 3 {
			continue
		}
		m := mountPt{Dev: unescapeMount(f[0]), Path: unescapeMount(f[1]), FS: f[2]}
		if !realFS[m.FS] || skipMount(m.Path) {
			continue
		}
		out = append(out, m)
	}
	return out
}

var reMountDarwin = regexp.MustCompile(`^(\S+) on (.+) \(([^,)]+)(?:, ([^)]*))?\)$`)

// parseMountsDarwin lee la salida de `mount`: "/dev/disk4s1 on /Volumes/Datos (exfat, local, ...)".
func parseMountsDarwin(s string) []mountPt {
	var out []mountPt
	for _, ln := range strings.Split(s, "\n") {
		m := reMountDarwin.FindStringSubmatch(strings.TrimSpace(ln))
		if m == nil {
			continue
		}
		mp := mountPt{Dev: m[1], Path: m[2], FS: m[3]}
		opts := m[4]
		if strings.Contains(opts, "nobrowse") || skipMount(mp.Path) || !realFS[mp.FS] {
			continue
		}
		if mp.Path != "/" && !strings.HasPrefix(mp.Path, "/Volumes/") {
			continue
		}
		out = append(out, mp)
	}
	return out
}

const maxDisks = 16

var errTimeout = errors.New("tiempo de espera agotado")

// diskUsageTimeout evita que un montaje de red caído bloquee el muestreo.
func diskUsageTimeout(path string, d time.Duration) (total, used, dev uint64, err error) {
	type res struct {
		t, u, d uint64
		err     error
	}
	ch := make(chan res, 1)
	go func() {
		t, u, dv, e := diskUsage(path)
		ch <- res{t, u, dv, e}
	}()
	select {
	case r := <-ch:
		return r.t, r.u, r.d, r.err
	case <-time.After(d):
		return 0, 0, 0, errTimeout
	}
}
