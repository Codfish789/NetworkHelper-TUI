param(
    [ValidateSet("build", "test", "race", "vet", "fmt", "dist", "clean")]
    [string]$Target = "build",
    [string]$Version = "1.10.0"
)

$ErrorActionPreference = "Stop"
$Commit = (git rev-parse --short HEAD 2>$null)
if (-not $Commit) { $Commit = "dev" }
$Date = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
$LdFlags = "-s -w -X github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo.Version=$Version -X github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo.Commit=$Commit -X github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo.BuildDate=$Date"

$prevCgo  = $env:CGO_ENABLED
$prevGOOS = $env:GOOS
$prevArch = $env:GOARCH

try {
    switch ($Target) {
        "build" {
            New-Item -ItemType Directory -Force -Path "bin" | Out-Null
            $env:CGO_ENABLED = "0"
            go build -trimpath -ldflags $LdFlags -o "bin/nhctl.exe" ./cmd/nhctl
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
        }
        "fmt"  {
            gofmt -s -w .
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
        }
        "vet"  {
            go vet ./...
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
        }
        "test" {
            go test -count=1 ./...
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
        }
        "race" {
            go test -race -count=1 ./...
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
        }
        "dist" {
            if (Test-Path "dist") { Remove-Item -Recurse -Force "dist" }
            New-Item -ItemType Directory -Force -Path "dist" | Out-Null
            $matrix = @(
                @{ OS = "linux";   ARCH = "amd64"; EXT = "" },
                @{ OS = "linux";   ARCH = "arm64"; EXT = "" },
                @{ OS = "windows"; ARCH = "amd64"; EXT = ".exe" },
                @{ OS = "windows"; ARCH = "arm64"; EXT = ".exe" },
                @{ OS = "darwin";  ARCH = "amd64"; EXT = "" },
                @{ OS = "darwin";  ARCH = "arm64"; EXT = "" }
            )
            foreach ($m in $matrix) {
                $env:CGO_ENABLED = "0"; $env:GOOS = $m.OS; $env:GOARCH = $m.ARCH
                $out = "dist/nhctl-$($m.OS)-$($m.ARCH)$($m.EXT)"
                Write-Host "Building $out..."
                go build -trimpath -ldflags $LdFlags -o $out ./cmd/nhctl
                if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
            }
        }
        "clean" {
            Remove-Item -Force -ErrorAction SilentlyContinue "bin/nhctl.exe", "bin/nhctl"
            if (Test-Path "dist") { Remove-Item -Recurse -Force "dist" }
        }
    }
} finally {
    if ($null -eq $prevCgo)  { Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue } else { $env:CGO_ENABLED = $prevCgo }
    if ($null -eq $prevGOOS) { Remove-Item Env:GOOS        -ErrorAction SilentlyContinue } else { $env:GOOS        = $prevGOOS }
    if ($null -eq $prevArch) { Remove-Item Env:GOARCH      -ErrorAction SilentlyContinue } else { $env:GOARCH      = $prevArch }
}
