<#
.SYNOPSIS
  Builds the TypeScript + Vite frontend (with self-hosted pdfjs-dist) and embeds it
  into a single Windows executable (redmine-knowledge-hub.exe).
#>
$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent $MyInvocation.MyCommand.Path
$WebDir = Join-Path $Root "web"

Write-Host "==> 1/3 Building frontend (TypeScript + Vite + pdfjs-dist)..."
Push-Location $WebDir
try {
    if (-not (Test-Path "node_modules")) {
        npm.cmd install
        if ($LASTEXITCODE -ne 0) { throw "npm install failed" }
    }
    npm.cmd test
    if ($LASTEXITCODE -ne 0) { throw "npm test failed" }
    npm.cmd run build
    if ($LASTEXITCODE -ne 0) { throw "npm run build failed" }
} finally {
    Pop-Location
}

Write-Host "==> 2/3 Running Go tests..."
Push-Location $Root
try {
    $goExe = (Get-Command go -ErrorAction SilentlyContinue).Source
    if (-not $goExe) {
        $goExe = "C:\Program Files\Go\bin\go.exe"
    }
    & $goExe vet ./...
    if ($LASTEXITCODE -ne 0) { throw "go vet failed" }
    & $goExe test ./...
    if ($LASTEXITCODE -ne 0) { throw "go test failed" }

    Write-Host "==> 3/3 Building single executable (redmine-knowledge-hub.exe)..."
    & $goExe build -trimpath -ldflags "-s -w" -o redmine-knowledge-hub.exe ./cmd/server
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }

    $item = Get-Item "redmine-knowledge-hub.exe"
    Write-Host ("Done! Built {0} ({1:N2} MB)" -f $item.Name, ($item.Length / 1MB))
} finally {
    Pop-Location
}
