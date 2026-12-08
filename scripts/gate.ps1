#requires -Version 5.1
# Гейт проекта: прогоняет то, что уже есть в репозитории.
# Ничего не устанавливает и не качает. Падение = новые поломки.
#
#   pwsh -File scripts/gate.ps1
#   pwsh -File scripts/gate.ps1 -SkipDocker

[CmdletBinding()]
param(
  [switch]$SkipDocker
)

$ErrorActionPreference = 'Continue'
$root = Split-Path -Parent $PSScriptRoot
$failures = New-Object System.Collections.Generic.List[string]
$skips = New-Object System.Collections.Generic.List[string]

function Have([string]$name) {
  return [bool](Get-Command $name -ErrorAction SilentlyContinue)
}

function Step([string]$name, [scriptblock]$action) {
  Write-Host ""
  Write-Host "== $name" -ForegroundColor Cyan
  try {
    & $action
    if ($LASTEXITCODE -ne 0 -and $null -ne $LASTEXITCODE) {
      $failures.Add("$name (exit $LASTEXITCODE)")
      Write-Host "   ПРОВАЛ" -ForegroundColor Red
    } else {
      Write-Host "   ok" -ForegroundColor Green
    }
  } catch {
    $failures.Add("$name ($($_.Exception.Message))")
    Write-Host "   ПРОВАЛ: $($_.Exception.Message)" -ForegroundColor Red
  }
}

Write-Host "Гейт LINORIAN" -ForegroundColor White
Write-Host "Корень: $root"

# --- Backend ---
if (Test-Path -LiteralPath (Join-Path $root 'go.mod')) {
  if (Have 'go') {
    Step 'go vet' { & go vet ./... }
    Step 'go test' { & go test ./... }
    Step 'go build' { & go build ./... }
  } else {
    # Молчаливый пропуск backend — это не проверка: go.mod уже есть.
    $failures.Add('go.mod есть, но Go не найден в PATH — backend не проверен')
  }
} else {
  $skips.Add('go.mod нет — backend ещё не начат')
}

# --- Frontend ---
# Основное место — apps/web; каталог web/ поддерживается, пока идёт переезд.
$web = Join-Path $root 'apps\web'
if (-not (Test-Path -LiteralPath (Join-Path $web 'package.json'))) {
  $legacy = Join-Path $root 'web'
  if (Test-Path -LiteralPath (Join-Path $legacy 'package.json')) { $web = $legacy }
}
$webPkg = Join-Path $web 'package.json'
$webModules = Join-Path $web 'node_modules'
if (Test-Path -LiteralPath $webPkg) {
  $pkg = Get-Content -LiteralPath $webPkg -Raw | ConvertFrom-Json
  $scripts = $pkg.scripts
  if (-not (Test-Path -LiteralPath $webModules)) {
    $skips.Add('apps/web: node_modules нет — выполните npm --prefix apps/web install')
  } elseif (Have 'npm') {
    if ($scripts -and $scripts.PSObject.Properties.Name -contains 'typecheck') {
      Step 'web typecheck' { & npm --prefix $web run typecheck }
    } else {
      $skips.Add('web: скрипта typecheck нет')
    }
    if ($scripts -and $scripts.PSObject.Properties.Name -contains 'test') {
      Step 'web test' { & npm --prefix $web run test -- --run }
    } else {
      $skips.Add('web: скрипта test нет')
    }
  } else {
    $skips.Add('npm не найден в PATH, frontend пропущен')
  }
} else {
  $skips.Add('apps/web/package.json нет — frontend ещё не начат')
}

# --- Инфраструктура ---
if (-not $SkipDocker) {
  $compose = @('compose.yaml', 'compose.yml', 'docker-compose.yaml', 'docker-compose.yml') |
    ForEach-Object { Join-Path $root $_ } | Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
  if ($compose) {
    if (Have 'docker') {
      # На чистом клоне .env нет; для проверки синтаксиса достаточно примера.
      $envFile = Join-Path $root '.env'
      if (-not (Test-Path -LiteralPath $envFile)) { $envFile = Join-Path $root '.env.example' }
      Step 'docker compose config' { & docker compose --env-file $envFile -f $compose config --quiet }
    } else {
      $skips.Add('docker не найден в PATH, compose пропущен')
    }
  } else {
    $skips.Add('compose-файла нет — инфраструктура ещё не начата')
  }
}

# --- Документация ---
Step 'docs links' { & (Join-Path $PSScriptRoot 'check-docs.ps1') }

# --- Итог ---
Write-Host ""
if ($skips.Count -gt 0) {
  Write-Host "Пропущено:" -ForegroundColor Yellow
  foreach ($s in $skips) { Write-Host "  - $s" -ForegroundColor DarkYellow }
}
if ($failures.Count -gt 0) {
  Write-Host "ПРОВАЛЫ:" -ForegroundColor Red
  foreach ($f in $failures) { Write-Host "  - $f" -ForegroundColor Red }
  exit 1
}
Write-Host "Гейт пройден." -ForegroundColor Green
exit 0
