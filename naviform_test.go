// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func isolate(t *testing.T) {
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("APPDATA", d)
	t.Setenv("XDG_CONFIG_HOME", d)
	t.Setenv("NAVIDROME_URL", "")
	t.Setenv("NAVIDROME_USER", "")
	t.Setenv("NAVIDROME_PASSWORD", "")
}

func newTestApp(t *testing.T, cfg Config) (*App, tcell.SimulationScreen) {
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Fini)
	s.SetSize(100, 30)
	cfg.Interval = time.Second
	a := newApp(s, cfg)
	a.layout()
	return a, s
}

func typeStr(a *App, s string) {
	for _, r := range s {
		a.dlgKey(tcell.NewEventKey(tcell.KeyRune, r, 0))
	}
}
func press(a *App, k tcell.Key) { a.dlgKey(tcell.NewEventKey(k, 0, 0)) }

func TestSaveNavidromeCfgPreservesOtherFields(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "plexmon.json")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(`{"plex":{"url":"http://x:1","token":"T"},"retention_days":30,"futuro":{"a":1}}`), 0o600)
	w, note, err := saveNavidromeCfg(p, "http://nd:4533", "miguel", `pa"ss`)
	if err != nil || w != p || note != "" {
		t.Fatalf("guardar: %v %q %q", err, w, note)
	}
	var d map[string]any
	b, _ := os.ReadFile(p)
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	nd := d["navidrome"].(map[string]any)
	if nd["url"] != "http://nd:4533" || nd["user"] != "miguel" || nd["password"] != `pa"ss` {
		t.Errorf("navidrome: %v", nd)
	}
	if d["retention_days"].(float64) != 30 || d["futuro"] == nil || d["plex"].(map[string]any)["token"] != "T" {
		t.Errorf("se perdieron campos: %v", d)
	}
	// y lo lee loadFileCfg
	fc, _, err := loadFileCfg(p)
	if err != nil || fc.Navidrome.Password != `pa"ss` || fc.Plex.Token != "T" {
		t.Errorf("loadFileCfg: %v %+v", err, fc)
	}
	// JSON corrupto: no se pisa
	os.WriteFile(p, []byte("{no es json"), 0o600)
	if _, _, err := saveNavidromeCfg(p, "http://nd", "", ""); err == nil {
		t.Error("debería negarse a sobrescribir un JSON inválido")
	}
	if b, _ := os.ReadFile(p); string(b) != "{no es json" {
		t.Error("el fichero corrupto fue modificado")
	}
}

func TestCleanNaviURL(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "  ": "", "nas:4533": "http://nas:4533", "https://m.example.com/": "https://m.example.com",
		"http://127.0.0.1:4533": "http://127.0.0.1:4533",
	} {
		if got, err := cleanNaviURL(in); err != nil || got != want {
			t.Errorf("%q -> %q (%v), esperaba %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ftp://x", "http://", "://x"} {
		if _, err := cleanNaviURL(bad); err == nil {
			t.Errorf("%q debería ser inválida", bad)
		}
	}
}

func TestStartupWarning(t *testing.T) {
	isolate(t)
	a, s := newTestApp(t, Config{})
	a.startupChecks()
	if !a.dlg || a.dlgKind != dlgNaviWarn {
		t.Fatal("sin configuración debe avisar al arrancar")
	}
	a.draw()
	out := dump(s)
	for _, w := range []string{"Aviso: Navidrome", "no está configurado", "Configurar", "Más tarde", "No avisar más"} {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q en el aviso", w)
		}
	}
	// la ventana Servidor lo recuerda siempre
	a.closeDlg()
	a.apply(NewDemoSource().Poll())
	a.draw()
	if !strings.Contains(dump(s), "sin configurar (F9)") {
		t.Error("la ventana Servidor debe indicar que Navidrome no está configurado")
	}
	// credenciales incompletas: también avisa
	b, _ := newTestApp(t, Config{NaviURL: "http://nd:4533"})
	b.startupChecks()
	if !b.dlg || b.naviIssue() != "creds" {
		t.Error("URL sin credenciales debe avisar")
	}
	// configuración completa o demo: sin aviso
	for _, cfg := range []Config{{NaviURL: "http://nd", NaviUser: "u", NaviPass: "p"}, {Demo: true}} {
		c, _ := newTestApp(t, cfg)
		c.startupChecks()
		if c.dlg {
			t.Errorf("no debería avisar con %+v", cfg)
		}
	}
	// "No avisar más" se recuerda
	press(a, tcell.KeyEsc)
	a.openDlg(dlgNaviWarn)
	typeStr(a, "n")
	if a.dlg || !a.user.NaviWarnOff || !loadUserCfg().NaviWarnOff {
		t.Error("'No avisar más' debe cerrarse y persistir")
	}
	d, _ := newTestApp(t, Config{})
	d.startupChecks()
	if d.dlg {
		t.Error("tras 'No avisar más' no debe volver a avisar")
	}
}

func mockNavidrome(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("u") != "miguel" {
			fmt.Fprint(w, `{"subsonic-response":{"status":"failed","error":{"code":40,"message":"Wrong username or password"}}}`)
			return
		}
		fmt.Fprint(w, `{"subsonic-response":{"status":"ok","serverVersion":"0.53.3","nowPlaying":{"entry":[]}}}`)
	}))
}

func TestNaviFormFlow(t *testing.T) {
	isolate(t)
	srv := mockNavidrome(t)
	defer srv.Close()
	cfgPath := filepath.Join(t.TempDir(), "plexmon.json")
	a, s := newTestApp(t, Config{ConfigFile: cfgPath})
	a.apply(NewDemoSource().Poll())
	a.startupChecks()
	typeStr(a, "c") // Configurar
	if a.dlgKind != dlgNaviForm || a.form == nil {
		t.Fatal("no se abrió el formulario")
	}
	// URL preseleccionada: se borra y se escribe la del servidor de prueba
	press(a, tcell.KeyCtrlU)
	typeStr(a, srv.URL)
	press(a, tcell.KeyTab)
	typeStr(a, "miguel")
	press(a, tcell.KeyTab)
	typeStr(a, "secreto")
	a.draw()
	out := dump(s)
	if !strings.Contains(out, "Configurar Navidrome") || !strings.Contains(out, "*******") || strings.Contains(out, "secreto") {
		t.Errorf("el formulario debe enmascarar la contraseña:\n%s", out)
	}
	u, user, pass := a.form.fields()
	if ok, msg := testNavidrome(u, user, pass); !ok || !strings.Contains(msg, "0.53.3") {
		t.Errorf("probar: %v %q", ok, msg)
	}
	if ok, msg := testNavidrome(u, "otro", pass); ok || !strings.Contains(msg, "40") {
		t.Errorf("credenciales malas: %v %q", ok, msg)
	}
	// resultado asíncrono de "Probar"
	a.handle(&naviTestEvent{t: time.Now(), ok: true, msg: "Conexión correcta: prueba"})
	a.draw()
	if !strings.Contains(dump(s), "Conexión correcta: prueba") {
		t.Error("el resultado de Probar no se muestra")
	}
	press(a, tcell.KeyEnter) // Intro en un campo = guardar
	if a.dlg || a.form != nil {
		t.Fatalf("el formulario debería cerrarse tras guardar")
	}
	if !a.navi || a.cfg.NaviURL != srv.URL || a.cfg.NaviUser != "miguel" {
		t.Errorf("no se aplicó en caliente: %+v navi=%v", a.cfg, a.navi)
	}
	fc, path, err := loadFileCfg(cfgPath)
	if err != nil || path != cfgPath || fc.Navidrome.URL != srv.URL || fc.Navidrome.Password != "secreto" {
		t.Errorf("no se persistió: %v %+v", err, fc)
	}
	a.draw()
	if !strings.Contains(dump(s), "Navidrome guardado") {
		t.Error("falta el mensaje de confirmación")
	}
	// reabrir muestra los valores guardados; vaciar la URL desactiva Navidrome
	a.openNaviForm()
	if string(a.form.vals[0]) != srv.URL || string(a.form.vals[1]) != "miguel" {
		t.Error("el formulario no precarga la configuración")
	}
	press(a, tcell.KeyCtrlU)
	press(a, tcell.KeyEnter)
	if a.navi || a.snaps["navidrome"].Svc != "" {
		t.Error("URL vacía debe desactivar Navidrome")
	}
	if fc, _, _ := loadFileCfg(cfgPath); fc.Navidrome.URL != "" {
		t.Error("la desactivación debe persistirse")
	}
}

func TestNaviFormValidationAndCancel(t *testing.T) {
	isolate(t)
	a, _ := newTestApp(t, Config{ConfigFile: filepath.Join(t.TempDir(), "p.json")})
	a.openNaviForm()
	press(a, tcell.KeyCtrlU)
	typeStr(a, "ftp://mal")
	press(a, tcell.KeyEnter)
	if !a.dlg || a.form.ok || !strings.Contains(a.form.msg, "URL no válida") {
		t.Errorf("URL inválida debe mostrar error y no cerrar: %q", a.form.msg)
	}
	press(a, tcell.KeyEsc)
	if a.dlg || a.form != nil || a.navi {
		t.Error("Esc debe cancelar sin aplicar nada")
	}
	// modo demo no guarda
	d, _ := newTestApp(t, Config{Demo: true, ConfigFile: filepath.Join(t.TempDir(), "d.json")})
	d.openNaviForm()
	press(d, tcell.KeyEnter)
	if !d.dlg || !strings.Contains(d.form.msg, "demo") {
		t.Error("en demo no debe guardar")
	}
	if _, err := os.Stat(d.cfg.ConfigFile); err == nil {
		t.Error("en demo no debe crearse el fichero")
	}
}

func TestNaviFormEnvWarning(t *testing.T) {
	isolate(t)
	t.Setenv("NAVIDROME_URL", "http://otra:4533")
	a, s := newTestApp(t, Config{ConfigFile: filepath.Join(t.TempDir(), "p.json")})
	a.openNaviForm()
	press(a, tcell.KeyEnter)
	a.draw()
	if !strings.Contains(dump(s), "NAVIDROME_URL del entorno") {
		t.Error("debe avisar de que el entorno prevalece al arrancar")
	}
}

func TestNaviDialogsSmallTerminal(t *testing.T) {
	isolate(t)
	a, s := newTestApp(t, Config{})
	s.SetSize(80, 24)
	a.layout()
	a.apply(NewDemoSource().Poll())
	a.startupChecks()
	a.draw()
	if os.Getenv("DUMP") != "" {
		fmt.Print(dump(s))
	}
	a.openNaviForm()
	a.form.msg, a.form.ok = "Conexión correcta: Navidrome 0.53.3, 1 reproducción(es) ahora", true
	typeStr(a, "x")
	press(a, tcell.KeyTab)
	typeStr(a, "miguel")
	press(a, tcell.KeyTab)
	typeStr(a, "secreto")
	press(a, tcell.KeyTab)
	a.draw()
	if os.Getenv("DUMP") != "" {
		fmt.Print(dump(s))
	}
}

func TestFindLocalTokenFromSupportDir(t *testing.T) {
	isolate(t)
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "Plex Media Server"), 0o755)
	os.WriteFile(filepath.Join(d, "Plex Media Server", "Preferences.xml"), []byte(`<Preferences PlexOnlineToken="abc123XYZ" />`), 0o600)
	t.Setenv("PLEX_MEDIA_SERVER_APPLICATION_SUPPORT_DIR", d)
	if tok, src := findLocalToken(); tok != "abc123XYZ" || src == "" {
		t.Errorf("token=%q src=%q", tok, src)
	}
	found := false
	for _, h := range userHomes() {
		if h == os.Getenv("HOME") || h == os.Getenv("USERPROFILE") {
			found = true
		}
	}
	if !found {
		t.Errorf("userHomes debe incluir el home actual: %v", userHomes())
	}
}
