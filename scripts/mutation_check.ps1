<#
.SYNOPSIS
  Targeted mutation testing script for Redmine Knowledge Hub.
  Injects deliberate single-point faults (mutants) into critical security and business logic,
  verifies that the test suite KILLS every mutant (exits non-zero), and always restores files.
#>
$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot

$mutants = @(
    @{
        Name    = "M1: SSRF host/scheme check bypassed"
        File    = "internal\redmine\client.go"
        Find    = 'if !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) {'
        Replace = 'if false && (!strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host)) {'
        TestCmd = { go test -count=1 ./internal/redmine }
    },
    @{
        Name    = "M2: SSRF userinfo check bypassed"
        File    = "internal\redmine\client.go"
        Find    = 'if u.User != nil {'
        Replace = 'if false && u.User != nil {'
        TestCmd = { go test -count=1 ./internal/redmine }
    },
    @{
        Name    = "M3: SSRF base subpath check bypassed"
        File    = "internal\redmine\client.go"
        Find    = 'if basePath != "" && u.Path != basePath && !strings.HasPrefix(u.Path, basePath+"/") {'
        Replace = 'if false && basePath != "" && u.Path != basePath && !strings.HasPrefix(u.Path, basePath+"/") {'
        TestCmd = { go test -count=1 ./internal/redmine }
    },
    @{
        Name    = "M4: Create routing sends non-routine to routine project"
        File    = "internal\config\config.go"
        Find    = 'if isRoutine && strings.TrimSpace(kbType) == "手順書" && c.CreateRouting.RoutineProcedureProject != "" {'
        Replace = 'if strings.TrimSpace(kbType) == "手順書" && c.CreateRouting.RoutineProcedureProject != "" {'
        TestCmd = { go test -count=1 ./internal/config }
    },
    @{
        Name    = "M5: Trusted proxy check disabled in resolveUser"
        File    = "internal\server\server.go"
        Find    = 'if s.trustedProxies[ip] {'
        Replace = 'if true || s.trustedProxies[ip] {'
        TestCmd = { go test -count=1 ./internal/server }
    },
    @{
        Name    = "M6: Explicit .mjs Content-Type header removed"
        File    = "internal\server\server.go"
        Find    = 'case ".js", ".mjs":'
        Replace = 'case ".js":'
        TestCmd = { go test -count=1 ./internal/server }
    },
    @{
        Name    = "M7: Same-day reaction undo disabled"
        File    = "internal\reactions\store.go"
        Find    = 'if cur.Daily[u] == today {'
        Replace = 'if false && cur.Daily[u] == today {'
        TestCmd = { go test -count=1 ./internal/reactions }
    },
    @{
        Name    = "M8: Protocol-relative // URL allowed in sanitizeHref"
        File    = "web\src\parser.ts"
        Find    = 'if (/^(https?:\/\/|mailto:|ghapp:|\/(?!\/)|\?article=|#)/i.test(trimmed)) {'
        Replace = 'if (/^(https?:\/\/|mailto:|ghapp:|\/|\?article=|#)/i.test(trimmed)) {'
        TestCmd = { Push-Location (Join-Path $Root "web"); try { npm.cmd test } finally { Pop-Location } }
    },
    @{
        Name    = "M9: HTML < escaping disabled in escapeHtml"
        File    = "web\src\parser.ts"
        Find    = ".replace(/</g, '&lt;')"
        Replace = ".replace(/</g, '<')"
        TestCmd = { Push-Location (Join-Path $Root "web"); try { npm.cmd test } finally { Pop-Location } }
    },
    @{
        Name    = "M10: IIS multi-user rate limit collapsed to shared proxy IP"
        File    = "internal\server\server.go"
        Find    = 'key := s.rateLimitKey(r)'
        Replace = 'key := clientIP(r.RemoteAddr)'
        TestCmd = { go test -count=1 ./internal/server }
    }
)

$killed = 0
$survived = @()

Push-Location $Root
try {
    foreach ($m in $mutants) {
        $fullPath = Join-Path $Root $m.File
        $orig = [System.IO.File]::ReadAllText($fullPath, [System.Text.Encoding]::UTF8)
        if (-not $orig.Contains($m.Find)) {
            Write-Host ("[ERROR] Target pattern not found for " + $m.Name) -ForegroundColor Red
            $survived += $m.Name
            continue
        }
        $mutated = $orig.Replace($m.Find, $m.Replace)
        try {
            [System.IO.File]::WriteAllText($fullPath, $mutated, (New-Object System.Text.UTF8Encoding($false)))
            $null = & $m.TestCmd 2>&1
            if ($LASTEXITCODE -ne 0) {
                Write-Host ("[KILLED]   " + $m.Name) -ForegroundColor Green
                $killed++
            } else {
                Write-Host ("[SURVIVED] " + $m.Name) -ForegroundColor Yellow
                $survived += $m.Name
            }
        } finally {
            [System.IO.File]::WriteAllText($fullPath, $orig, (New-Object System.Text.UTF8Encoding($false)))
        }
    }
} finally {
    Pop-Location
}

$total = $mutants.Count
$pct = [math]::Round(($killed * 100.0) / $total, 1)
Write-Host ""
Write-Host ("Mutation Score: {0}/{1} ({2}%)" -f $killed, $total, $pct)
if ($survived.Count -gt 0) {
    Write-Host "Surviving mutants:" -ForegroundColor Red
    $survived | ForEach-Object { Write-Host ("  - " + $_) -ForegroundColor Red }
    exit 1
}
exit 0
