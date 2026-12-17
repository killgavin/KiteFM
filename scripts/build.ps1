$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")
New-Item -ItemType Directory -Force dist | Out-Null
$env:CGO_ENABLED = "0"
$targets = @(
    @{ OS = "windows"; Arch = "amd64"; Out = "../dist/kitefm-windows-amd64.exe" },
    @{ OS = "linux";   Arch = "amd64"; Out = "../dist/kitefm-linux-amd64" },
    @{ OS = "linux";   Arch = "arm64"; Out = "../dist/kitefm-linux-arm64" },
    @{ OS = "darwin";  Arch = "arm64"; Out = "../dist/kitefm-darwin-arm64" }
)
Set-Location src
foreach ($t in $targets) {
    $env:GOOS = $t.OS
    $env:GOARCH = $t.Arch
    go build -trimpath -ldflags="-s -w" -o $t.Out .
    if ($LASTEXITCODE -ne 0) { throw "build failed: $($t.Out)" }
}
Get-ChildItem ../dist
