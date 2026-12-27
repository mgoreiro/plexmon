# plexmon — monitor TUI de Plex Media Server (estilo Turbo Vision)

Aplicación de terminal (Go + tcell), software libre bajo GPL v3 o posterior.
Repositorio: <https://github.com/mgoreiro/plexmon>

Aplicación de terminal (Go + tcell) para macOS (Intel y Apple Silicon) y Linux.
Un solo binario estático, sin dependencias.

## Ventanas

| Ventana | Contenido |
|---|---|
| Servidor | nombre, versión, latencia, nº de streams, tasa LAN/WAN actual, pico y total transferido |
| Sesiones activas | usuario, contenido, estado, modo (directo / dir.stream / transcode), cliente, IP, Mb/s, progreso |
| Tráfico | gráfica apilada LAN/WAN por segundo (escala temporal con `+` / `-`) |
| Conexiones TCP | conexiones establecidas contra el puerto de Plex, tipo LAN/WAN, cliente, duración y tasa |

## Descarga

Binarios en [Releases](https://github.com/mgoreiro/plexmon/releases): `plexmon-<versión>-{darwin,linux}-{arm64,amd64}.tar.gz`
(macOS Apple Silicon = `darwin-arm64`, macOS Intel = `darwin-amd64`). En macOS, tras descomprimir:
`xattr -d com.apple.quarantine plexmon`.

## Uso

```sh
./plexmon                       # servidor local, token autodetectado
./plexmon --url http://192.168.1.5:32400
PLEX_TOKEN=xxxx ./plexmon
./plexmon --demo                # datos sintéticos, sin servidor
```

Opciones: `--url` (o `PLEX_URL`), `--token` (mejor `PLEX_TOKEN`: los argumentos son visibles en `ps`),
`--interval` (por defecto 2s), `--demo`, `--version`.

**Token.** Si no se indica, se busca `PlexOnlineToken` en el `Preferences.xml` local del servidor
(`~/Library/Application Support/Plex Media Server/` en macOS, `/var/lib/plexmediaserver/...` en Linux).
Solo se lee en esta máquina y se envía únicamente al servidor configurado, en la cabecera `X-Plex-Token`.

## Teclas

`Tab`/`F6` cambiar ventana · `↑ ↓ PgUp PgDn` selección · `F5` ampliar · `+`/`-` escala de la gráfica ·
`F2` pausa · `F3` refrescar · `F10` o `Alt+letra` menús · `Alt-X` / `q` / `Ctrl-C` salir. Ratón soportado.
En macOS Terminal, active «Usar Option como tecla Meta» para `Alt`, o use `F10`.

## De dónde salen los datos

- Sesiones: `GET /status/sessions`.
- Gráfica: `GET /statistics/bandwidth?timespan=6` (bytes por segundo, LAN/WAN). Si el servidor no lo ofrece,
  se estima sumando el bitrate de las sesiones (la cabecera de la gráfica indica la fuente).
- Conexiones: `ss -tin` en Linux (con bytes por socket, así que hay tasa por conexión) y `netstat -an -p tcp`
  en macOS (sin contadores por conexión sin privilegios: la tasa aparece como `n/d`). No requiere root.

## Compilar

```sh
./build.sh          # o  .\build.ps1  en Windows
```

Genera `dist/plexmon-{darwin,linux}-{arm64,amd64}`. Tests: `go test ./...`
(`DUMP=1 go test -run TestRender -v` imprime la pantalla renderizada).

## Temas

Por defecto se usa `oscuro`. Cambie con `F8`, el menú «Tema», `--theme` o `PLEX_THEME`
(`auto`, `turbo`, `xterm256`, `ansi`, `ambar`, `verde`, `oscuro`; `--list-themes` los lista).
`auto` elige según los colores del terminal. La elección se guarda en el `config.json` del usuario
(`~/Library/Application Support/plexmon/` en macOS, `~/.config/plexmon/` en Linux), donde también se pueden
sobrescribir colores: `{"theme":"oscuro","colors":{"blue":"#101018","lgreen":"120"}}`.

## Autor y licencia

Miguel Gonzalez Oreiro · <mgoreiro@gmail.com>

Licencia GNU GPL v3 o posterior (ver [LICENSE](LICENSE); también desde la ayuda de la app, botón «Licencia»).
Este programa se distribuye SIN NINGUNA GARANTÍA.
