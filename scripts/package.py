#!/usr/bin/env python3
"""Empaqueta los binarios de dist/ (generados con build.sh) en release/*.tar.gz + SHA256SUMS.

Uso: python scripts/package.py v0.2.1

Cada paquete contiene: plexmon, LICENSE, README.md, install-daemon.sh y uninstall-daemon.sh
(los de su sistema operativo) y contrib/ con la configuración de ejemplo y el servicio de referencia.
"""
import hashlib, io, os, sys, tarfile

if len(sys.argv) != 2 or not sys.argv[1].startswith("v"):
    sys.exit("uso: python scripts/package.py vX.Y.Z")
v = sys.argv[1]
root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
os.chdir(root)
os.makedirs("release", exist_ok=True)

TEXT_EXT = (".sh", ".md", ".service", ".plist", ".example")

def read(path):
    data = open(path, "rb").read()
    if path.endswith(TEXT_EXT) or os.path.basename(path) == "LICENSE":
        data = data.replace(b"\r\n", b"\n")  # los scripts deben ir con LF
    return data

sums = []
for osn, arch in [("darwin", "arm64"), ("darwin", "amd64"), ("linux", "amd64"), ("linux", "arm64")]:
    sub = "macos" if osn == "darwin" else "linux"
    ref = "contrib/es.mgoreiro.plexmon.plist" if osn == "darwin" else "contrib/plexmon.service"
    files = [
        (f"dist/plexmon-{osn}-{arch}", "plexmon", 0o755),
        ("LICENSE", "LICENSE", 0o644),
        ("README.md", "README.md", 0o644),
        (f"contrib/{sub}/install-daemon.sh", "install-daemon.sh", 0o755),
        (f"contrib/{sub}/uninstall-daemon.sh", "uninstall-daemon.sh", 0o755),
        ("contrib/plexmon.json.example", "contrib/plexmon.json.example", 0o644),
        (ref, ref, 0o644),
    ]
    name = f"plexmon-{v}-{osn}-{arch}"
    path = f"release/{name}.tar.gz"
    with tarfile.open(path, "w:gz") as t:
        for src, dst, mode in files:
            data = read(src)
            ti = tarfile.TarInfo(f"{name}/{dst}")
            ti.size, ti.mode, ti.mtime = len(data), mode, int(os.path.getmtime(src))
            ti.uname = ti.gname = "root"
            t.addfile(ti, io.BytesIO(data))
    sums.append(f"{hashlib.sha256(open(path, 'rb').read()).hexdigest()}  {name}.tar.gz")
    print("OK", path)
open("release/SHA256SUMS", "w", newline="\n").write("\n".join(sums) + "\n")
