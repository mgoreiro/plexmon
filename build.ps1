# Compila binarios estáticos para macOS (Intel y ARM) y Linux (amd64 y arm64).
$ErrorActionPreference = "Stop"
$env:CGO_ENABLED = "0"
$targets = @(
  @{os="darwin"; arch="arm64"}, @{os="darwin"; arch="amd64"},
  @{os="linux";  arch="amd64"}, @{os="linux";  arch="arm64"}
)
New-Item -ItemType Directory -Force dist | Out-Null
foreach ($t in $targets) {
  $env:GOOS = $t.os; $env:GOARCH = $t.arch
  $out = "dist/plexmon-$($t.os)-$($t.arch)"
  go build -trimpath -ldflags "-s -w" -o $out .
  if ($LASTEXITCODE -ne 0) { throw "falló $out" }
  Write-Host "OK $out"
}
Remove-Item Env:GOOS, Env:GOARCH
