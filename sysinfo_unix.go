// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux || darwin

package main

import "syscall"

// diskUsage devuelve el tamaño y el espacio usado del volumen que contiene path, y su id de dispositivo.
// En APFS todos los volúmenes comparten contenedor: el uso es total menos libre.
func diskUsage(path string) (total, used, dev uint64, err error) {
	var fs syscall.Statfs_t
	if err = syscall.Statfs(path, &fs); err != nil {
		return
	}
	var st syscall.Stat_t
	if err = syscall.Stat(path, &st); err != nil {
		return
	}
	bs := uint64(fs.Bsize)
	return uint64(fs.Blocks) * bs, (uint64(fs.Blocks) - uint64(fs.Bfree)) * bs, uint64(st.Dev), nil
}
