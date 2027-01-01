// Copyright (C) 2026 Miguel Gonzalez Oreiro
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Actualización desde GitHub Releases. Solo se usa HTTPS, no se envía ningún dato del usuario
// (ni token, ni configuración) y el paquete se instala únicamente si su SHA-256 coincide con el
// de SHA256SUMS publicado en la misma release.
const updateRepo = "mgoreiro/plexmon"

var (
	updateAPI       = "https://api.github.com"
	updateURLPrefix = "https://github.com/" + updateRepo + "/releases/download/"
	updateClient    = &http.Client{Timeout: 2 * time.Minute}
	updateExe       = os.Executable // sustituible en los tests
)

const (
	maxSumsSize = 1 << 20
	maxPkgSize  = 64 << 20
	maxBinSize  = 128 << 20
)

type releaseInfo struct {
	Tag    string `json:"tag_name"`
	Name   string `json:"name"`
	Assets []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func (r *releaseInfo) asset(name string) string {
	for _, a := range r.Assets {
		if a.Name == name {
			return a.URL
		}
	}
	return ""
}

// parseVer devuelve los números de "v0.4.1", "0.4.0-rc1"... y si es una versión previa.
func parseVer(s string) (nums [3]int, pre bool, ok bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		pre = s[i] == '-'
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return nums, false, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nums, false, false
		}
		nums[i] = n
	}
	return nums, pre, true
}

// newerVersion: true si latest es estrictamente posterior a cur.
func newerVersion(latest, cur string) bool {
	l, lpre, ok1 := parseVer(latest)
	c, cpre, ok2 := parseVer(cur)
	if !ok1 || !ok2 || lpre {
		return false
	}
	for i := range l {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return cpre // 0.4.0 es posterior a 0.4.0-rc1
}

// checkUpdate consulta la última release publicada (no incluye borradores ni pre-releases).
func checkUpdate() (*releaseInfo, error) {
	req, _ := http.NewRequest("GET", updateAPI+"/repos/"+updateRepo+"/releases/latest", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "plexmon")
	resp, err := updateClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("no se pudo consultar GitHub: %s", errText(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub respondió %s", resp.Status)
	}
	var r releaseInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return nil, fmt.Errorf("respuesta de GitHub no válida: %w", err)
	}
	if _, _, ok := parseVer(r.Tag); !ok {
		return nil, fmt.Errorf("versión no reconocida: %q", r.Tag)
	}
	return &r, nil
}

func updateGet(url string, limit int64) ([]byte, error) {
	if !strings.HasPrefix(url, updateURLPrefix) {
		return nil, fmt.Errorf("URL de descarga no permitida")
	}
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "plexmon")
	resp, err := updateClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("descarga fallida: %s", errText(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("descarga fallida: %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("descarga fallida: %s", errText(err))
	}
	if int64(len(b)) > limit {
		return nil, errors.New("el fichero descargado es demasiado grande")
	}
	return b, nil
}

// fetchBinary descarga el paquete de esta plataforma, verifica su SHA-256 y devuelve el binario.
func fetchBinary(r *releaseInfo) ([]byte, error) {
	name := fmt.Sprintf("plexmon-%s-%s-%s", r.Tag, runtime.GOOS, runtime.GOARCH)
	pkgURL, sumsURL := r.asset(name+".tar.gz"), r.asset("SHA256SUMS")
	if pkgURL == "" {
		return nil, fmt.Errorf("la release %s no tiene paquete para %s/%s", r.Tag, runtime.GOOS, runtime.GOARCH)
	}
	if sumsURL == "" {
		return nil, errors.New("la release no publica SHA256SUMS: no se instala sin verificar")
	}
	sums, err := updateGet(sumsURL, maxSumsSize)
	if err != nil {
		return nil, err
	}
	want := ""
	for _, ln := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(ln); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name+".tar.gz" {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return nil, errors.New("SHA256SUMS no incluye este paquete")
	}
	pkg, err := updateGet(pkgURL, maxPkgSize)
	if err != nil {
		return nil, err
	}
	got := sha256.Sum256(pkg)
	if hex.EncodeToString(got[:]) != want {
		return nil, errors.New("la suma SHA-256 no coincide: descarga descartada")
	}
	return extractBinary(pkg, name+"/plexmon")
}

// minBinSize descarta paquetes vacíos o truncados (el binario real pesa varios MB).
var minBinSize = 1 << 20

func extractBinary(pkg []byte, member string) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(pkg))
	if err != nil {
		return nil, fmt.Errorf("paquete no válido: %w", err)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, errors.New("el paquete no contiene el binario")
		}
		if err != nil {
			return nil, fmt.Errorf("paquete no válido: %w", err)
		}
		if h.Name != member || h.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(tr, maxBinSize+1))
		if err != nil || int64(len(b)) > maxBinSize || len(b) < minBinSize {
			return nil, errors.New("el binario del paquete no es válido")
		}
		return b, nil
	}
}

// installUpdate sustituye el ejecutable actual por bin (escritura atómica en su mismo directorio).
// Si no hay permiso, deja el binario verificado en fallbackDir y devuelve el comando para instalarlo.
func installUpdate(bin []byte, tag, fallbackDir string) (string, error) {
	exe, err := updateExe()
	if err != nil {
		return "", err
	}
	exe = strings.TrimSuffix(exe, " (deleted)") // Linux, si ya se actualizó una vez en esta sesión
	if p, e := filepath.EvalSymlinks(exe); e == nil {
		exe = p
	}
	tmp := exe + ".new"
	if err = os.WriteFile(tmp, bin, 0o755); err == nil {
		if err = os.Chmod(tmp, 0o755); err == nil {
			if err = os.Rename(tmp, exe); err == nil {
				return "Instalada la versión " + strings.TrimPrefix(tag, "v") + " en " + exe, nil
			}
		}
		_ = os.Remove(tmp)
	}
	if !errors.Is(err, os.ErrPermission) {
		return "", fmt.Errorf("no se pudo instalar en %s: %w", exe, err)
	}
	if e := os.MkdirAll(fallbackDir, 0o755); e != nil {
		return "", fmt.Errorf("sin permiso para escribir en %s", filepath.Dir(exe))
	}
	alt := filepath.Join(fallbackDir, "plexmon-"+strings.TrimPrefix(tag, "v"))
	if e := os.WriteFile(alt, bin, 0o755); e != nil {
		return "", fmt.Errorf("sin permiso para escribir en %s", filepath.Dir(exe))
	}
	return "", &needSudoError{alt: alt, exe: exe}
}

// needSudoError: el binario está descargado y verificado pero hace falta root para colocarlo.
type needSudoError struct{ alt, exe string }

func (e *needSudoError) Error() string {
	return fmt.Sprintf("sin permiso para escribir en %s. Descargada y verificada en %s. Instálala con: sudo install -m 755 %s %s",
		filepath.Dir(e.exe), e.alt, shQuote(e.alt), shQuote(e.exe))
}

func shQuote(s string) string {
	if !strings.ContainsAny(s, " '\"\\$`!&;|<>()*?[]{}~#") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
