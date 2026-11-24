param(
    [ValidateSet("build", "test", "race", "vet", "fmt", "dist", "clean")]
    [string]$Target = "build",
    [string]$Version = "1.0.0-alpha.1"
)

$ErrorActionPreference = "Stop"
$Commit = (git rev-parse --short HEAD 2>$null)
if (-not $Commit) { $Commit = "dev" }
$Date = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
$LdFlags = "-s -w -X github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo.Version=$Version -X github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo.Commit=$Commit -X github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo.BuildDate=$Date"

switch ($Target) {
    "build" {
        New-Item -ItemType Directory -Force -Path "bin" | Out-Null
        $env:CGO_ENABLED = "0"
        go build -trimpath -ldflags $LdFlags -o "bin/nhctl.exe" ./cmd/nhctl
    }
    "fmt"  { gofmt -s -w . }
    "vet"  { go vet ./... }
    "test" { go test -count=1 ./... }
    "race" { go test -race -count=1 ./... }
    "dist" {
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
        }
        Remove-Item Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
    }
    "clean" {
        Remove-Item -Force -ErrorAction SilentlyContinue "bin/nhctl.exe", "bin/nhctl"
        if (Test-Path "dist") { Remove-Item -Recurse -Force "dist" }
    }
}
