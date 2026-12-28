// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func signalTerm(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }

// detach separa el proceso hijo de la TUI (nueva sesión) para que sobreviva a su cierre.
func detach(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func isRoot() bool { return os.Geteuid() == 0 }
