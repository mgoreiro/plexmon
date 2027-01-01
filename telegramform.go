// Copyright (C) 2026 Miguel Gonzalez Oreiro <mgoreiro@gmail.com>
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// openTelegramForm abre el formulario con lo que hay guardado en plexmon.json (no con lo que venga del
// entorno, para no escribir en el fichero un token que solo estaba en una variable).
func (a *App) openTelegramForm() {
	var tc TelegramCfg
	if fc, _, err := loadFileCfg(a.cfg.ConfigFile); err == nil {
		tc = fc.Telegram
	}
	a.form = &naviForm{kind: 1, vals: [3][]rune{[]rune(tc.Token), []rune(formatChatIDs(tc.ChatIDs)), []rune(formatReports(tc.Reports))}}
	if os.Getenv("PLEXMON_TELEGRAM_TOKEN") != "" {
		a.form.msg, a.form.ok = "Nota: PLEXMON_TELEGRAM_TOKEN está definida y prevalece sobre el token del fichero", true
	}
	a.openDlg(dlgNaviForm)
}

// tgParse valida los tres campos del formulario.
func (f *naviForm) tgParse() (TelegramCfg, error) {
	tc := TelegramCfg{Token: strings.TrimSpace(string(f.vals[0]))}
	if tc.Token != "" && !strings.Contains(tc.Token, ":") {
		return tc, fmt.Errorf("el token no parece válido (formato 123456:ABC..., se obtiene con @BotFather)")
	}
	var err error
	if tc.ChatIDs, err = parseChatIDs(string(f.vals[1])); err != nil {
		return tc, err
	}
	if tc.Reports, err = parseReports(string(f.vals[2])); err != nil {
		return tc, err
	}
	return tc, nil
}

// testTelegram valida el token y envía un mensaje de prueba a cada chat configurado.
func testTelegram(tc TelegramCfg) (bool, string) {
	if tc.Token == "" {
		return false, "Falta el token del bot"
	}
	b, err := NewBot(tc, nil, nil)
	if err != nil {
		return false, "Error: " + err.Error()
	}
	var me struct {
		Username string `json:"username"`
	}
	if err := b.call("getMe", url.Values{}, &me); err != nil {
		return false, "Error: " + err.Error()
	}
	if len(tc.ChatIDs) == 0 {
		return true, fmt.Sprintf("Bot @%s válido. Escríbale /id para obtener su Chat ID y añádalo", me.Username)
	}
	sent, fails := 0, []string{}
	for _, id := range tc.ChatIDs {
		if err := b.sendText(id, "✅ <b>plexmon</b>: conexión de prueba desde la TUI"); err != nil {
			fails = append(fails, fmt.Sprintf("%d (%v)", id, err))
		} else {
			sent++
		}
	}
	if len(fails) > 0 {
		return false, fmt.Sprintf("Bot @%s válido, pero falló el envío a: %s", me.Username, strings.Join(fails, "; "))
	}
	return true, fmt.Sprintf("Bot @%s válido; mensaje de prueba enviado a %d chat(s)", me.Username, sent)
}

func (a *App) tgTest() {
	f := a.form
	tc, err := f.tgParse()
	if err != nil {
		f.msg, f.ok = err.Error(), false
		return
	}
	f.msg, f.ok, f.busy = "Probando (se enviará un mensaje a los chats indicados)...", true, true
	go func() {
		ok, msg := testTelegram(tc)
		_ = a.s.PostEvent(&naviTestEvent{t: time.Now(), ok: ok, msg: msg})
	}()
}

func (a *App) tgSave() {
	f := a.form
	tc, err := f.tgParse()
	if err != nil {
		f.msg, f.ok = err.Error(), false
		return
	}
	if a.cfg.Demo {
		f.msg, f.ok = "Modo demo: la configuración no se guarda", false
		return
	}
	reports := tc.Reports
	if reports == nil {
		reports = []ReportSpec{}
	}
	ids := tc.ChatIDs
	if ids == nil {
		ids = []int64{}
	}
	written, note, err := saveSectionCfg(a.cfg.ConfigFile, "telegram", map[string]any{"token": tc.Token, "chat_ids": ids, "reports": reports, "notify": a.cfg.Telegram.Notify, "alerts": a.cfg.Telegram.Alerts})
	if err != nil {
		f.msg, f.ok = "No se pudo guardar: "+err.Error(), false
		return
	}
	a.cfg.ConfigFile = written
	a.cfg.Telegram = tc
	a.form = nil
	a.closeDlg()
	msg := "Telegram guardado · reinicie el daemon para aplicarlo (Configuración → Daemon)"
	switch {
	case tc.Token == "":
		msg = "Telegram guardado sin token (bot desactivado)"
	case len(tc.ChatIDs) == 0:
		msg = "Telegram guardado, pero sin Chat IDs el bot no atenderá a nadie · reinicie el daemon"
	}
	if os.Getenv("PLEXMON_TELEGRAM_TOKEN") != "" {
		msg += " · AVISO: PLEXMON_TELEGRAM_TOKEN del entorno prevalece"
	}
	if note != "" {
		msg += " · " + note
	}
	a.flash = msg
	a.flashUntil = time.Now().Add(12 * time.Second)
}
