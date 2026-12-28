// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	launchdLabel = "es.mgoreiro.plexmon"
	systemdUnit  = "plexmon.service"
)

// Sustituibles en los tests.
var (
	goos            = runtime.GOOS
	stopProc        = signalTerm
	spawnDaemon     = realSpawn
	systemdUnitPath = "/etc/systemd/system/" + systemdUnit
	runCmd          = func(name string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
)

func launchAgentPath() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Library", "LaunchAgents", launchdLabel+".plist")
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// DaemonStatus es lo que muestra la TUI sobre el daemon.
type DaemonStatus struct {
	Mode      string // launchd | systemd | manual
	Installed bool   // hay servicio del sistema instalado (launchd/systemd)
	Running   bool
	PID       int
	Detail    string // salida resumida del gestor de servicios
	Info      DaemonInfo
	HaveInfo  bool
	Err       string
}

func daemonMode() string {
	switch {
	case goos == "darwin" && fileExists(launchAgentPath()):
		return "launchd"
	case goos == "linux" && fileExists(systemdUnitPath):
		return "systemd"
	}
	return "manual"
}

func guiDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

var rePID = regexp.MustCompile(`(?m)^\s*pid = (\d+)`)

func daemonStatus(cfg Config) DaemonStatus {
	st := DaemonStatus{Mode: daemonMode()}
	st.Installed = st.Mode != "manual"
	st.Info, st.HaveInfo = readDaemonInfo(candidateDataDirs(cfg.DataDir)...)
	now := time.Now()
	switch st.Mode {
	case "launchd":
		out, err := runCmd("launchctl", "print", guiDomain()+"/"+launchdLabel)
		if err != nil {
			st.Detail = "servicio instalado pero no cargado"
			break
		}
		st.Running = strings.Contains(out, "state = running")
		if m := rePID.FindStringSubmatch(out); m != nil {
			st.PID, _ = strconv.Atoi(m[1])
		}
		st.Detail = map[bool]string{true: "launchd: en ejecución", false: "launchd: cargado, no en ejecución"}[st.Running]
	case "systemd":
		out, _ := runCmd("systemctl", "is-active", systemdUnit)
		out = strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
		st.Running = out == "active"
		st.Detail = "systemd: " + firstNonEmpty(out, "desconocido")
		if p, err := runCmd("systemctl", "show", systemdUnit, "-p", "MainPID", "--value"); err == nil {
			st.PID, _ = strconv.Atoi(strings.TrimSpace(p))
		}
	default:
		st.Running = st.HaveInfo && st.Info.alive(now)
		if st.Running {
			st.PID = st.Info.PID
		}
		st.Detail = "sin servicio instalado: se controla como proceso"
	}
	return st
}

// serviceCmd ejecuta un comando de servicio; si hace falta root usa sudo sin contraseña.
func serviceCmd(args ...string) (string, error) {
	if isRoot() {
		return runCmd(args[0], args[1:]...)
	}
	out, err := runCmd("sudo", append([]string{"-n"}, args...)...)
	if err != nil {
		return out, fmt.Errorf("se necesitan permisos de administrador; ejecute en una terminal: sudo %s", strings.Join(args, " "))
	}
	return out, nil
}

// daemonAction arranca, para o reinicia el daemon y espera a que el estado cambie.
func daemonAction(cfg Config, act string) (string, error) {
	st := daemonStatus(cfg)
	var err error
	switch st.Mode {
	case "launchd":
		err = launchdAct(act, st)
	case "systemd":
		_, err = serviceCmd("systemctl", act, systemdUnit)
	default:
		err = manualAct(cfg, act, st)
	}
	if err != nil {
		return "", err
	}
	want := act != "stop"
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if now := daemonStatus(cfg); now.Running == want {
			return map[string]string{"start": "Daemon arrancado", "stop": "Daemon parado", "restart": "Daemon reiniciado"}[act], nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	if want {
		return "", fmt.Errorf("el daemon no llegó a arrancar; revise su log (%s)", daemonLogHint(st.Mode))
	}
	return "", fmt.Errorf("el daemon sigue en ejecución")
}

func daemonLogHint(mode string) string {
	switch mode {
	case "launchd":
		h, _ := os.UserHomeDir()
		return filepath.Join(h, "Library/Logs/plexmon.log")
	case "systemd":
		return "journalctl -u plexmon"
	}
	return manualLogPath()
}

func launchdAct(act string, st DaemonStatus) error {
	loaded := strings.Contains(st.Detail, "launchd:")
	target := guiDomain() + "/" + launchdLabel
	var out string
	var err error
	switch act {
	case "stop":
		if !loaded {
			return nil
		}
		out, err = runCmd("launchctl", "bootout", target)
	case "restart":
		if loaded {
			out, err = runCmd("launchctl", "kickstart", "-k", target)
			break
		}
		fallthrough
	default: // start
		if loaded {
			out, err = runCmd("launchctl", "kickstart", target)
		} else if out, err = runCmd("launchctl", "bootstrap", guiDomain(), launchAgentPath()); err != nil {
			out, err = runCmd("launchctl", "load", "-w", launchAgentPath())
		}
	}
	if err != nil {
		return fmt.Errorf("launchctl: %s", firstNonEmpty(out, err.Error()))
	}
	return nil
}

func manualLogPath() string { return filepath.Join(filepath.Dir(userDataDir()), "plexmon-daemon.log") }

func manualAct(cfg Config, act string, st DaemonStatus) error {
	switch act {
	case "restart":
		if err := manualAct(cfg, "stop", st); err != nil {
			return err
		}
		for i := 0; i < 20 && daemonStatus(cfg).Running; i++ {
			time.Sleep(250 * time.Millisecond)
		}
		return manualAct(cfg, "start", daemonStatus(cfg))
	case "stop":
		if !st.Running {
			return nil
		}
		if err := stopProc(st.PID); err != nil {
			return fmt.Errorf("no se pudo parar el proceso %d: %v", st.PID, err)
		}
		return nil
	}
	if st.Running {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"daemon"}
	if cfg.ConfigFile != "" {
		args = append(args, "--config", cfg.ConfigFile)
	}
	if cfg.DataDir != "" {
		args = append(args, "--data-dir", cfg.DataDir)
	}
	return spawnDaemon(exe, args)
}

// realSpawn lanza el daemon como proceso independiente, con su salida en un fichero de log.
func realSpawn(exe string, args []string) error {
	logp := manualLogPath()
	_ = os.MkdirAll(filepath.Dir(logp), 0o700)
	lf, err := os.OpenFile(logp, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer lf.Close()
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = lf, lf
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // evita zombis si termina mientras la TUI sigue abierta
	return nil
}
