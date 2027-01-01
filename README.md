# plexmon — monitor TUI de Plex Media Server (estilo Turbo Vision)

Aplicación de terminal (Go + tcell), software libre bajo GPL v3 o posterior.
Repositorio: <https://github.com/mgoreiro/plexmon>

Aplicación de terminal (Go + tcell) para macOS (Intel y Apple Silicon) y Linux.
Un solo binario estático, sin dependencias.

## Ventanas

| Ventana | Contenido |
|---|---|
| Servidor | nombre, versión, latencia, nº de streams, tasa LAN/WAN actual, pico y total transferido |
| Sesiones activas | Plex y Navidrome: usuario, contenido, estado, modo (directo / dir.stream / transcode), cliente, IP, Mb/s, progreso |
| Tráfico | gráfica apilada LAN/WAN; ventanas de 1 min a 30 días (`1`-`9`, `0`, `d`, `m`, `+`/`-`) y filtro por servicio (`s`) |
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

`Tab`/`F6` cambiar ventana · `↑ ↓ PgUp PgDn` selección · `F5` ampliar · `1`-`9` `0` `d` `m` `+`/`-` ventana de la gráfica · `s` servicio ·
`F2` pausa · `F3` refrescar · `F4` daemon · `F7` Telegram · `F9` Navidrome · `F10` o `Alt+letra` menús · `Alt-X` / `q` / `Ctrl-C` salir. Ratón soportado.
En macOS Terminal, active «Usar Option como tecla Meta» para `Alt`, o use `F10`.

## De dónde salen los datos

- Sesiones: `GET /status/sessions`.
- Gráfica: `GET /statistics/bandwidth?timespan=6` (bytes por segundo, LAN/WAN). Si el servidor no lo ofrece,
  se estima sumando el bitrate de las sesiones (la cabecera de la gráfica indica la fuente).
- Conexiones: `ss -tin` en Linux (con bytes por socket, así que hay tasa por conexión) y `netstat -an -p tcp`
  en macOS (sin contadores por conexión sin privilegios: la tasa aparece como `n/d`). No requiere root.

## Navidrome

**Desde la TUI:** `F9` (o Configuración → Navidrome...) abre un formulario con URL, usuario y contraseña (enmascarada).
«Probar» comprueba la conexión y las credenciales; «Guardar» lo escribe en `plexmon.json` (conservando el resto de
campos, permisos 600) y lo aplica al instante, sin reiniciar. Una URL vacía desactiva Navidrome. Si no puede escribir
en el fichero cargado (p. ej. `/etc/plexmon/`), guarda en el del usuario y lo avisa (el daemon del sistema no lo leerá).
Si hay variables `NAVIDROME_*` en el entorno, prevalecen sobre el fichero al arrancar (la TUI lo advierte al guardar).

**Aviso de arranque:** si Navidrome no está configurado (o falta usuario/contraseña), la TUI lo advierte con un diálogo
(«Configurar», «Más tarde», «No avisar más»; esto último se recuerda) y la ventana Servidor muestra `○ sin configurar (F9)`.
El daemon registra el mismo aviso en su log.

**Por línea de comandos o fichero:** se activa indicando su URL (`--navidrome-url`, `NAVIDROME_URL` o `plexmon.json`). Las sesiones salen de la API
Subsonic `getNowPlaying`; hace falta un usuario y contraseña (`NAVIDROME_USER` / `NAVIDROME_PASSWORD` o `plexmon.json`).
La contraseña no se envía: se usa autenticación por token (`md5(contraseña+salt)`). Sin credenciales solo se
muestran las conexiones TCP al puerto. El tráfico es exacto en Linux (contadores por socket); en macOS se estima
con el bitrate de las reproducciones, repartido entre las conexiones LAN/WAN abiertas (la cabecera de la gráfica
indica la fuente: `conexiones` o `estimado`).

## Historial y daemon

`plexmon daemon` sondea Plex y Navidrome sin interfaz y guarda el tráfico agregado por minuto en
`traffic-AAAA-MM-DD.csv` (UTC; columnas `minuto_unix,servicio,bytes_lan,bytes_wan,pico_bytes_s,max_streams`).
La TUI lo lee para las ventanas de más de 3 horas (6 h, 12 h, 24 h, 7 d, 30 d). Sin daemon esas ventanas solo
muestran lo acumulado mientras la TUI está abierta. Retención: 365 días (`retention_days`).

**Configuración** (`plexmon.json`, la lee el daemon y la TUI): `--config`, `$PLEXMON_CONFIG`, `/etc/plexmon/plexmon.json`
o `~/.config/plexmon/plexmon.json` (`~/Library/Application Support/plexmon/` en macOS). Ver `contrib/plexmon.json.example`.
Contiene credenciales: `chmod 600` (o `640` con el grupo del servicio).

**Instalación con script.** Cada paquete de la release incluye `install-daemon.sh` y `uninstall-daemon.sh` de su sistema.
Descomprima el paquete y ejecute, desde su carpeta:

```sh
./install-daemon.sh            # pregunta por Navidrome (opcional) y lo deja arrancado
./install-daemon.sh --help     # opciones: --navidrome-url, --navidrome-user, -y, --no-start, --dry-run, --prefix
./uninstall-daemon.sh          # quita el servicio; conserva configuración e historial (--purge los borra)
```

- **Linux (systemd):** se re-ejecuta con `sudo`; crea el usuario `plexmon`, `/etc/plexmon/plexmon.json` (640, root:plexmon),
  `/usr/local/bin/plexmon` y la unidad `plexmon.service`; el historial queda en `/var/lib/plexmon`. Si encuentra el token
  de Plex del servidor local, ofrece copiarlo a la configuración (el servicio no corre como el usuario de Plex).
- **macOS (launchd):** se ejecuta como su usuario (sin sudo salvo para copiar el binario a `/usr/local/bin`); crea
  `~/Library/Application Support/plexmon/plexmon.json` (600) y el LaunchAgent `es.mgoreiro.plexmon`; el registro va a
  `~/Library/Logs/plexmon.log`. El token de Plex se autodetecta.
- Ninguno sobrescribe una configuración existente. Con `--dry-run` muestran lo que harían sin tocar nada.
- Las contraseñas se piden en silencio o se pasan por `NAVIDROME_PASSWORD`, nunca como argumento.

**Instalación manual** (alternativa): copie `contrib/plexmon.service` (Linux) o `contrib/es.mgoreiro.plexmon.plist` (macOS)
a su sitio, cree `plexmon.json` a partir de `contrib/plexmon.json.example` (con permisos 600/640) y habilite el servicio.
Como demonio del sistema en macOS (root) el token de Plex debe ir en la configuración. `--data-dir` o `PLEXMON_DATA` cambian la ruta del historial.

## Configuración y control del daemon desde la TUI

El menú **Configuración** reúne tres diálogos:

- **Navidrome…** (`F9`): URL, usuario y contraseña; se aplica al instante (ver sección Navidrome).
- **Telegram…** (`F7`): token del bot (enmascarado), Chat IDs e informes programados en una línea
  (`08:00 24h grafica; lun 09:00 7d; cada 6h`). «Probar» valida el token y envía un mensaje de prueba a cada chat.
  Se guarda en la sección `telegram` de `plexmon.json`; el bot vive en el daemon, así que hay que **reiniciarlo** para aplicarlo.
  La TUI muestra, no obstante, lo que hay en el fichero (no un token que solo esté en `PLEXMON_TELEGRAM_TOKEN`).
- **Daemon…** (`F4`): estado (en ejecución/parado, pid, desde cuándo, servicios, estado del bot de Telegram y problemas) y botones
  Iniciar / Parar / Reiniciar / Actualizar. La ventana Servidor muestra también una línea `Daemon` (con terminales altos).

Cómo controla el daemon, según cómo esté instalado:

| Sistema | Instalado con `install-daemon.sh` | Sin instalar |
|---|---|---|
| macOS | `launchctl` (bootstrap / bootout / kickstart) sobre el LaunchAgent del usuario | lanza `plexmon daemon` como proceso independiente (log en `plexmon-daemon.log`) y lo para con SIGTERM |
| Linux | `systemctl start/stop/restart plexmon`; si no eres root usa `sudo -n` y, si pide contraseña, te muestra el comando exacto para ejecutarlo en una terminal | igual que macOS |

El daemon escribe `daemon.json` (sin secretos, legible por todos) en su directorio de datos cada 10 s; de ahí sale la información
detallada. Si en Linux el `plexmon.json` del sistema pertenece a root, la TUI guarda en el del usuario y lo avisa
(el daemon del sistema no lo leerá): ejecuta la TUI con `sudo` para editar el fichero del sistema.

## Recursos del servidor

La ventana *Servidor* muestra una línea «Sistema» con CPU, RAM y disco (más alto, se añaden las líneas del daemon y el
historial), y `Ventana > Recursos del servidor...` (`Ctrl-R`) abre el detalle con barras, carga media y cada volumen.
El bot los devuelve con `/recursos` o con el botón `🖥 Recursos` del menú.

- **Linux:** `/proc/stat`, `/proc/meminfo`, `/proc/loadavg` y `statfs`. La RAM es total menos *MemAvailable*.
- **macOS:** `top`, `vm_stat` y `sysctl`; la memoria usada es activa + cableada + comprimida. En APFS el uso del disco
  es el del contenedor (los volúmenes comparten espacio).
- **Discos:** todas las unidades montadas (internas, externas, USB y de red; sin los sistemas virtuales) más el directorio de
  datos de plexmon, una vez por volumen. Un montaje de red caído no bloquea el muestreo (3 s de límite por volumen).
- **Plex y Navidrome:** CPU (100 % = un núcleo) y RAM de sus procesos (`Plex Media Server`, `Plex Transcoder`..., `navidrome`),
  en el detalle y en el bot. Si el servidor está en otra máquina no aparecen.
- **Histórico:** el daemon guarda cada minuto la CPU y RAM medias, el disco más lleno y el consumo de Plex/Navidrome en
  `resources-AAAA-MM-DD.csv` (misma retención que el tráfico). `/recursos 24h` manda el texto y una gráfica del período, y el
  detalle de la TUI dibuja la evolución de los últimos minutos.

## Actualizaciones desde la TUI

`Ayuda > Buscar actualizaciones...` (o `Ctrl-U`) consulta la última release publicada en GitHub y, si es
posterior a la instalada, la descarga, comprueba su SHA-256 contra el `SHA256SUMS` de la release y sustituye
el binario actual. No se envía ningún dato tuyo; solo se descarga de `github.com/mgoreiro/plexmon`.

- Si el binario está en una carpeta sin permiso de escritura (p. ej. `/usr/local/bin`), la copia verificada
  queda en el directorio de datos y el diálogo muestra el `sudo install ...` exacto para colocarla.
- Tras instalar, el botón «Reiniciar daemon» reinicia el servicio para que use la versión nueva; la TUI
  abierta sigue con la antigua hasta que la cierres y la vuelvas a abrir.
- Nunca se actualiza sola: solo cuando lo pides desde el diálogo.

## Bot de Telegram (solo en modo daemon)

El daemon puede conectarse a un bot de Telegram para enviarte resúmenes periódicos y responder a comandos.
La TUI no lo usa: el bot solo existe mientras el daemon esté en marcha.

1. Crea el bot con [@BotFather](https://t.me/BotFather) (`/newbot`) y copia el token.
2. Pon el token en `plexmon.json` (o en la variable `PLEXMON_TELEGRAM_TOKEN`) y reinicia el daemon.
3. Escribe `/id` al bot: te contesta con el id de tu chat. Añádelo a `chat_ids` y reinicia.

```json
"telegram": {
  "token": "123456:ABC...",
  "chat_ids": [123456789],
  "reports": [
    {"schedule": "08:00",         "window": "24h", "charts": true},
    {"schedule": "lun 09:00",     "window": "7d"},
    {"schedule": "every 6h"}
  ]
}
```

**Informes (`reports`)** — `schedule`: `"08:00"` (diario), `"lun 09:00"` / `"mon 09:00"` (semanal; `dom lun mar mie jue vie sab`)
o `"cada 6h"` / `"every 6h"` (mínimo 5 min). `window` es el período resumido (`90m`, `24h`, `7d`, `30d`, `hoy`, `semana`, `mes`;
por defecto el propio período: 24 h, 7 d o el intervalo). `charts: true` adjunta una gráfica por servicio. Se usa la hora local del daemon.

**Comandos:** `/resumen [período]` (por defecto 24h) · `/ahora` (tráfico y reproducciones en curso) ·
`/grafica [plex|navidrome|todos] [período]` (por defecto 6h) · `/id` · `/ayuda`.

**Menú con botones (`/menu`):** pulsa `/menu` (o el botón de menú de Telegram) para manejarlo todo sin escribir comandos:
📊 Resumen (1h, 6h, 24h, 7d, 30d, hoy) · 📡 Ahora (con botón Actualizar) · 📈 Gráficas por servicio y período ·
⚙️ Configuración (versión, servicios, intervalo, retención, rutas, chats e informes; **nunca** muestra token ni contraseñas) ·
⏰ Programación.

**Programar desde Telegram:** en ⏰ Programación puedes ➕ añadir un informe con un asistente (diario / semanal / cada N horas →
hora o día → período que resume → gráficas sí/no → confirmar; la hora, la duración y el período se pueden elegir con botones o escribir),
📤 enviarlo ahora, 🗑 borrarlo y ⏸ pausar o ▶️ reanudar todos. Los cambios se aplican al instante, sin reiniciar el daemon.
**Avisos de reproducción (`notify`)** — `{"plex": true, "navidrome": false}`: cuando empieza una reproducción el bot envía a
los chats autorizados el medio, el cliente (usuario, reproductor, plataforma, IP y si es LAN o WAN) y el ancho de banda
(bitrate y modo directo/transcodificado). Cada servicio se activa por separado, también desde el menú del bot
(`🔔 Avisos`). Al arrancar el daemon no se avisa de lo que ya estaba sonando. En Navidrome cada pista nueva cuenta como una
reproducción, y solo la ve si el cliente informa de «now playing» (`scrobble` con `submission=false`).

**Caída de un servicio** — si Plex o Navidrome dejan de responder durante 3 lecturas seguidas, el bot avisa con el motivo
(`🔴 Plex no responde: ...`) y, cuando vuelven, con el tiempo que estuvieron caídos (`🟢`). Un fallo suelto no avisa, y
Navidrome sin credenciales no cuenta como caída. Está siempre activo mientras el bot esté configurado.

**Alertas (`alerts`)** — además de las reproducciones y las caídas: `wan_mbps` (tráfico WAN sostenido por encima del límite; 0 o
ausente lo desactiva), `disk_pct` (volumen por encima de ese % de uso; 90 por defecto, 0 lo desactiva) y `update_check`
(avisa una vez de cada versión nueva publicada; consulta GitHub una vez al día sin enviar datos; `false` lo desactiva).
También avisa, una vez, si falla la escritura del historial, y cuando se recupera.

**Exportar** — `/exportar [período]` (o `📤 Exportar` en el menú) envía dos CSV con las fechas en UTC: tráfico por minuto y
recursos por minuto.

Se guardan en `bot-state.json` dentro del directorio de datos (el daemon de Linux no puede escribir en `/etc/plexmon`) y **prevalecen**
sobre `reports` de plexmon.json mientras exista ese fichero; «↩ Valores del fichero» lo borra y vuelve a plexmon.json.
El token y los `chat_ids` solo se cambian en plexmon.json (o desde la TUI): por seguridad no se pueden modificar desde el chat.

**Seguridad:** el bot solo atiende a los chats de `chat_ids`; cualquier otro recibe únicamente su propio id (limitado a una respuesta por minuto)
y no ve ningún dato. El token nunca se escribe en el log. Mantén `plexmon.json` con permisos 600/640. Las gráficas y resúmenes salen de las
estadísticas de tráfico que ya guarda el daemon, y viajan por Telegram (cifrado en tránsito, no de extremo a extremo): contienen
usuarios, títulos y equipos que están reproduciendo en `/ahora`.

## Compilar

```sh
./build.sh          # o  .\build.ps1  en Windows
```

Genera `dist/plexmon-{darwin,linux}-{arm64,amd64}`; `python scripts/package.py vX.Y.Z` crea los `.tar.gz` de `release/`. Tests: `go test ./...`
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
