// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestReportsTextRoundTrip(t *testing.T) {
	in := "08:00 24h grafica; lun 09:00 7d; cada 6h; every 12h g; dom 10:30"
	rs, err := parseReports(in)
	if err != nil || len(rs) != 5 {
		t.Fatalf("%v %+v", err, rs)
	}
	if !rs[0].Charts || rs[0].Window != "24h" || rs[1].Schedule != "lun 09:00" || rs[2].Schedule != "cada 6h" || !rs[3].Charts || rs[4].Window != "" {
		t.Errorf("mal interpretado: %+v", rs)
	}
	again, err := parseReports(formatReports(rs))
	if err != nil || fmt.Sprint(again) != fmt.Sprint(rs) {
		t.Errorf("ida y vuelta: %v %+v", err, again)
	}
	if rs, err := parseReports("  ;  "); err != nil || len(rs) != 0 {
		t.Errorf("vacío: %v %v", rs, err)
	}
	for _, bad := range []string{"25:00", "lun", "every 1m", "08:00 24h 7d", "08:00 zzz", "nunca 09:00"} {
		if _, err := parseReports(bad); err == nil {
			t.Errorf("%q debería fallar", bad)
		}
	}
	ids, err := parseChatIDs("123456, -1001234 ;55")
	if err != nil || len(ids) != 3 || ids[1] != -1001234 {
		t.Errorf("ids: %v %v", ids, err)
	}
	for _, bad := range []string{"abc", "12.5", "0"} {
		if _, err := parseChatIDs(bad); err == nil {
			t.Errorf("%q debería fallar", bad)
		}
	}
	if formatChatIDs(ids) != "123456, -1001234, 55" {
		t.Error(formatChatIDs(ids))
	}
}

func TestMenusConfiguracion(t *testing.T) {
	isolate(t)
	a, s := newTestApp(t, Config{})
	var titles []string
	for _, m := range a.menus {
		titles = append(titles, m.title)
	}
	if !strings.Contains(strings.Join(titles, " "), "~C~onfiguración") {
		t.Fatalf("falta el menú Configuración: %v", titles)
	}
	a.handle(tcell.NewEventKey(tcell.KeyRune, 'c', tcell.ModAlt))
	a.draw()
	out := dump(s)
	for _, w := range []string{"Navidrome...", "Telegram...", "Daemon...", "F4", "F7", "F9"} {
		if !strings.Contains(out, w) {
			t.Errorf("menú: falta %q\n%s", w, out)
		}
	}
	// 't' dentro del menú abre el formulario de Telegram
	a.handle(tcell.NewEventKey(tcell.KeyRune, 't', 0))
	if !a.dlg || a.form == nil || a.form.kind != 1 {
		t.Error("Configuración → Telegram no abre el formulario")
	}
	a.formCancel()
	a.handle(tcell.NewEventKey(tcell.KeyF4, 0, 0))
	if !a.dlg || a.dlgKind != dlgDaemon {
		t.Error("F4 debe abrir el diálogo del daemon")
	}
}

func TestTelegramFormFlow(t *testing.T) {
	isolate(t)
	f := newFakeTG(t)
	telegramAPI = f.srv.URL
	defer func() { telegramAPI = "https://api.telegram.org" }()
	cfgPath := filepath.Join(t.TempDir(), "plexmon.json")
	os.WriteFile(cfgPath, []byte(`{"plex":{"token":"T"},"navidrome":{"url":"http://nd","user":"u","password":"p"},"extra":1}`), 0o600)
	a, s := newTestApp(t, Config{ConfigFile: cfgPath})
	a.openTelegramForm()
	typeStr(a, "1:TOKEN123")
	press(a, tcell.KeyTab)
	typeStr(a, "42, -100777")
	press(a, tcell.KeyTab)
	typeStr(a, "08:00 24h grafica; lun 09:00 7d")
	a.draw()
	out := dump(s)
	for _, w := range []string{"Configurar bot de Telegram", "Token del bot", "Chat IDs", "Informes", "********"} {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q\n%s", w, out)
		}
	}
	if strings.Contains(out, "1:TOKEN123") {
		t.Error("el token debe estar enmascarado")
	}
	tc, err := a.form.tgParse()
	if err != nil {
		t.Fatal(err)
	}
	if ok, msg := testTelegram(tc); !ok || !strings.Contains(msg, "plexmon_bot") || !strings.Contains(msg, "2 chat") {
		t.Errorf("probar: %v %q", ok, msg)
	}
	if !strings.Contains(f.all(), "42|") || !strings.Contains(f.all(), "-100777|") {
		t.Errorf("no se envió el mensaje de prueba a ambos chats:\n%s", f.all())
	}
	if ok, msg := testTelegram(TelegramCfg{Token: "OTRO:x"}); ok || !strings.Contains(msg, "Unauthorized") || strings.Contains(msg, "OTRO:x") {
		t.Errorf("token malo: %v %q", ok, msg)
	}
	press(a, tcell.KeyEnter) // guardar
	if a.dlg || a.form != nil {
		t.Fatal("debería cerrarse")
	}
	fc, _, err := loadFileCfg(cfgPath)
	if err != nil || fc.Telegram.Token != "1:TOKEN123" || len(fc.Telegram.ChatIDs) != 2 || len(fc.Telegram.Reports) != 2 || !fc.Telegram.Reports[0].Charts {
		t.Errorf("no se guardó: %v %+v", err, fc.Telegram)
	}
	if fc.Plex.Token != "T" || fc.Navidrome.URL != "http://nd" {
		t.Error("se perdió otra configuración")
	}
	var raw map[string]any
	b, _ := os.ReadFile(cfgPath)
	json.Unmarshal(b, &raw)
	if raw["extra"] == nil {
		t.Error("se perdieron campos desconocidos")
	}
	a.draw()
	if !strings.Contains(dump(s), "reinicie el daemon") {
		t.Error("debe indicar que hay que reiniciar el daemon")
	}
	// reabrir precarga desde el fichero
	a.openTelegramForm()
	if string(a.form.vals[0]) != "1:TOKEN123" || string(a.form.vals[1]) != "42, -100777" || !strings.HasPrefix(string(a.form.vals[2]), "08:00 24h grafica; lun 09:00 7d") {
		t.Errorf("precarga: %q %q %q", string(a.form.vals[0]), string(a.form.vals[1]), string(a.form.vals[2]))
	}
	// validaciones
	press(a, tcell.KeyTab)
	typeStr(a, "abc")
	press(a, tcell.KeyEnter)
	if !a.dlg || a.form.ok || !strings.Contains(a.form.msg, "id de chat no válido") {
		t.Errorf("chat id inválido: %q", a.form.msg)
	}
	a.formCancel()
	// token mal formado
	a.openTelegramForm()
	press(a, tcell.KeyCtrlU)
	typeStr(a, "sintoken")
	press(a, tcell.KeyEnter)
	if !a.dlg || !strings.Contains(a.form.msg, "token no parece válido") {
		t.Errorf("token inválido: %q", a.form.msg)
	}
	a.formCancel()
	// el token del entorno no se vuelca al fichero
	t.Setenv("PLEXMON_TELEGRAM_TOKEN", "ENV:SECRETO")
	a.openTelegramForm()
	if strings.Contains(string(a.form.vals[0]), "SECRETO") {
		t.Error("el token del entorno no debe precargarse")
	}
}

func TestDaemonInfoAndStatusManual(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	goos = "linux"
	systemdUnitPath = filepath.Join(t.TempDir(), "no-existe.service")
	defer func() { goos = "windows"; systemdUnitPath = "/etc/systemd/system/plexmon.service" }()
	cfg := Config{DataDir: dir}
	if st := daemonStatus(cfg); st.Running || st.Mode != "manual" || st.HaveInfo {
		t.Errorf("sin daemon: %+v", st)
	}
	in := DaemonInfo{PID: os.Getpid(), Running: true, Version: "9.9", Started: time.Now().Add(-time.Hour), Updated: time.Now(),
		Services: []string{"plex", "navidrome"}, Telegram: "activo @bot", Problems: []string{"Plex: 401"}}
	if err := writeDaemonInfo(dir, in); err != nil {
		t.Fatal(err)
	}
	st := daemonStatus(cfg)
	if !st.Running || st.PID != os.Getpid() || !st.HaveInfo || st.Info.Telegram != "activo @bot" {
		t.Errorf("en marcha: %+v", st)
	}
	in.Updated = time.Now().Add(-5 * time.Minute) // el daemon dejó de escribir
	writeDaemonInfo(dir, in)
	if st := daemonStatus(cfg); st.Running {
		t.Error("un estado caducado no puede contar como en marcha")
	}
	in.Updated, in.Running = time.Now(), false
	writeDaemonInfo(dir, in)
	if st := daemonStatus(cfg); st.Running {
		t.Error("running=false")
	}
	// acciones manuales (sin lanzar procesos de verdad)
	var spawned [][]string
	var killed []int
	spawnDaemon = func(exe string, args []string) error {
		spawned = append(spawned, args)
		return writeDaemonInfo(dir, DaemonInfo{PID: os.Getpid(), Running: true, Version: "9.9", Started: time.Now(), Updated: time.Now()})
	}
	stopProc = func(pid int) error {
		killed = append(killed, pid)
		return writeDaemonInfo(dir, DaemonInfo{PID: pid, Running: false, Updated: time.Now()})
	}
	defer func() { spawnDaemon, stopProc = realSpawn, signalTerm }()
	cfg.ConfigFile = "/x/plexmon.json"
	msg, err := daemonAction(cfg, "start")
	if err != nil || msg != "Daemon arrancado" || len(spawned) != 1 || strings.Join(spawned[0], " ") != "daemon --config /x/plexmon.json --data-dir "+dir {
		t.Errorf("start: %v %q %v", err, msg, spawned)
	}
	if _, err := daemonAction(cfg, "start"); err != nil || len(spawned) != 1 {
		t.Error("start con el daemon ya en marcha no debe lanzar otro")
	}
	if msg, err := daemonAction(cfg, "stop"); err != nil || msg != "Daemon parado" || len(killed) != 1 {
		t.Errorf("stop: %v %q %v", err, msg, killed)
	}
	if msg, err := daemonAction(cfg, "restart"); err != nil || msg != "Daemon reiniciado" || len(spawned) != 2 {
		t.Errorf("restart: %v %q %v", err, msg, spawned)
	}
}

type fakeSvc struct {
	mu      sync.Mutex
	running bool
	calls   []string
}

func (f *fakeSvc) run(name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, cmd)
	switch {
	case strings.HasPrefix(cmd, "systemctl is-active"):
		return map[bool]string{true: "active", false: "inactive"}[f.running], nil
	case strings.HasPrefix(cmd, "systemctl show"):
		return "4321", nil
	case strings.HasPrefix(cmd, "sudo -n systemctl start"), strings.HasPrefix(cmd, "sudo -n systemctl restart"):
		f.running = true
	case strings.HasPrefix(cmd, "sudo -n systemctl stop"):
		f.running = false
	case strings.HasPrefix(cmd, "launchctl print"):
		if !f.running {
			return "Could not find service", fmt.Errorf("exit 113")
		}
		return "state = running\n\tpid = 77\n", nil
	case strings.HasPrefix(cmd, "launchctl bootstrap"), strings.HasPrefix(cmd, "launchctl kickstart"):
		f.running = true
	case strings.HasPrefix(cmd, "launchctl bootout"):
		f.running = false
	}
	return "", nil
}

func TestDaemonSystemd(t *testing.T) {
	isolate(t)
	unit := filepath.Join(t.TempDir(), "plexmon.service")
	os.WriteFile(unit, []byte("[Unit]"), 0o644)
	goos, systemdUnitPath = "linux", unit
	fs := &fakeSvc{}
	oldRun := runCmd
	runCmd = fs.run
	defer func() { goos, systemdUnitPath, runCmd = "windows", "/etc/systemd/system/plexmon.service", oldRun }()
	cfg := Config{DataDir: t.TempDir()}
	st := daemonStatus(cfg)
	if st.Mode != "systemd" || !st.Installed || st.Running || !strings.Contains(st.Detail, "inactive") {
		t.Errorf("parado: %+v", st)
	}
	if msg, err := daemonAction(cfg, "start"); err != nil || msg != "Daemon arrancado" {
		t.Fatalf("start: %v %q (%v)", err, msg, fs.calls)
	}
	if st := daemonStatus(cfg); !st.Running || st.PID != 4321 {
		t.Errorf("tras start: %+v", st)
	}
	if _, err := daemonAction(cfg, "stop"); err != nil || fs.running {
		t.Errorf("stop: %v", err)
	}
	// sin permisos de sudo: el error indica el comando a ejecutar
	runCmd = func(name string, args ...string) (string, error) {
		if name == "sudo" {
			return "sudo: a password is required", fmt.Errorf("exit 1")
		}
		return fs.run(name, args...)
	}
	_, err := daemonAction(cfg, "start")
	if err == nil || !strings.Contains(err.Error(), "sudo systemctl start plexmon.service") {
		t.Errorf("debe sugerir el comando: %v", err)
	}
}

func TestDaemonLaunchd(t *testing.T) {
	isolate(t)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	plist := launchAgentPath()
	os.MkdirAll(filepath.Dir(plist), 0o755)
	os.WriteFile(plist, []byte("<plist/>"), 0o644)
	goos = "darwin"
	fs := &fakeSvc{}
	oldRun := runCmd
	runCmd = fs.run
	defer func() { goos, runCmd = "windows", oldRun }()
	cfg := Config{DataDir: t.TempDir()}
	if st := daemonStatus(cfg); st.Mode != "launchd" || st.Running || !strings.Contains(st.Detail, "no cargado") {
		t.Errorf("parado: %+v", st)
	}
	if _, err := daemonAction(cfg, "start"); err != nil {
		t.Fatal(err, fs.calls)
	}
	if !strings.Contains(strings.Join(fs.calls, "\n"), "launchctl bootstrap gui/") {
		t.Errorf("start debe usar bootstrap si no está cargado: %v", fs.calls)
	}
	if st := daemonStatus(cfg); !st.Running || st.PID != 77 {
		t.Errorf("tras start: %+v", st)
	}
	fs.calls = nil
	if _, err := daemonAction(cfg, "restart"); err != nil || !strings.Contains(strings.Join(fs.calls, "\n"), "kickstart -k") {
		t.Errorf("restart: %v %v", err, fs.calls)
	}
	if _, err := daemonAction(cfg, "stop"); err != nil || fs.running {
		t.Errorf("stop: %v", err)
	}
}

func TestDaemonDialogRender(t *testing.T) {
	isolate(t)
	a, s := newTestApp(t, Config{})
	s.SetSize(80, 24)
	a.layout()
	a.dmn = &daemonDlg{}
	a.openDlg(dlgDaemon)
	a.draw()
	if !strings.Contains(dump(s), "consultando") {
		t.Error("antes de la primera consulta debe indicarlo")
	}
	a.onDaemonEvent(&daemonEvent{t: time.Now(), st: &DaemonStatus{Mode: "systemd", Installed: true, Running: true, PID: 4321,
		HaveInfo: true, Info: DaemonInfo{PID: 4321, Running: true, Started: time.Now().Add(-3 * time.Hour), Updated: time.Now(), Version: "0.3.1",
			Services: []string{"plex", "navidrome"}, Telegram: "activo @plexmon_bot, 1 chat(s), 2 informe(s)", Problems: []string{"Navidrome: sin credenciales"}}}})
	a.dmn.msg, a.dmn.ok = "Daemon reiniciado", true
	a.draw()
	out := dump(s)
	if os.Getenv("DUMP") != "" {
		fmt.Print(out)
	}
	for _, w := range []string{"Daemon", "en ejecución", "pid 4321", "servicio systemd", "activo @plexmon_bot", "Navidrome: sin credenciales", "Daemon reiniciado", "Iniciar", "Parar", "Reiniciar", "Actualizar", "Cerrar"} {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q\n%s", w, out)
		}
	}
	press(a, tcell.KeyEsc)
	if a.dlg || a.dmn != nil {
		t.Error("Esc cierra")
	}
	a.draw()
	if !strings.Contains(dump(s), "● activo (pid 4321)") && s != nil {
		// la línea Daemon de la ventana Servidor necesita ≥ 9 filas interiores; a 80x24 puede no caber
		t.Log("(la ventana Servidor no muestra la línea Daemon a 80x24)")
	}
	s.SetSize(120, 40)
	a.layout()
	a.draw()
	if !strings.Contains(dump(s), "● activo (pid 4321)") {
		t.Errorf("la ventana Servidor debe mostrar el daemon a 120x40:\n%s", dump(s))
	}
	// demo: no controla nada
	d, _ := newTestApp(t, Config{Demo: true})
	d.dmn = &daemonDlg{}
	d.openDlg(dlgDaemon)
	typeStr(d, "i")
	if d.dmn.busy || !strings.Contains(d.dmn.msg, "demo") {
		t.Error("en demo no debe iniciar nada")
	}
}

func TestTelegramFormRender(t *testing.T) {
	isolate(t)
	a, s := newTestApp(t, Config{ConfigFile: filepath.Join(t.TempDir(), "p.json")})
	s.SetSize(80, 24)
	a.layout()
	a.openTelegramForm()
	typeStr(a, "123456:ABCDEF")
	press(a, tcell.KeyTab)
	typeStr(a, "42")
	press(a, tcell.KeyTab)
	typeStr(a, "08:00 24h grafica; lun 09:00 7d; cada 6h")
	a.form.msg, a.form.ok = "Bot @plexmon_bot válido; mensaje de prueba enviado a 1 chat(s)", true
	a.draw()
	if os.Getenv("DUMP") != "" {
		fmt.Print(dump(s))
	}
}

func TestWatchdogDetectsStall(t *testing.T) {
	isolate(t)
	if stalled(time.Now(), time.Second) {
		// sin latido registrado no hay cuelgue que detectar
		heartbeat.Store(0)
	}
	beat()
	if stalled(time.Now(), time.Second) {
		t.Error("un latido reciente no es un cuelgue")
	}
	heartbeat.Store(time.Now().Add(-time.Minute).UnixNano())
	if !stalled(time.Now(), stallLimit) {
		t.Error("un latido de hace 1 minuto es un cuelgue")
	}
	dump := dumpStall()
	if !strings.Contains(dump, "cuelgue") || !strings.Contains(dump, "goroutine") {
		t.Errorf("el volcado debe incluir las goroutines:\n%.300s", dump)
	}
	got := make(chan string, 1)
	stop := make(chan struct{})
	defer close(stop)
	go watch(stop, func(d string) { got <- d })
	select {
	case d := <-got:
		if !strings.Contains(d, "goroutine") {
			t.Error("volcado vacío")
		}
	case <-time.After(10 * time.Second):
		t.Error("el vigilante no avisó del cuelgue")
	}
	heartbeat.Store(0)
}
