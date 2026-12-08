#requires -Version 5.1
# Проверка окружения: что установлено, чего не хватает, что это значит для гейта.
# Ничего не устанавливает.
#
#   pwsh -File scripts/check-env.ps1

$ErrorActionPreference = 'Continue'

$checks = @(
  @{ Name = 'git';            Required = $true;  Hint = 'winget install --id Git.Git -e' },
  @{ Name = 'go';             Required = $true;  Hint = 'winget install --id GoLang.Go -e' },
  @{ Name = 'docker';         Required = $true;  Hint = 'winget install --id Docker.DockerDesktop -e' },
  @{ Name = 'node';           Required = $false; Hint = 'winget install --id OpenJS.NodeJS.LTS -e' },
  @{ Name = 'npm';            Required = $false; Hint = 'идёт вместе с Node' }
)

$missing = New-Object System.Collections.Generic.List[string]
$present = New-Object System.Collections.Generic.List[string]

Write-Host "Окружение HORHI Genealogy" -ForegroundColor White
Write-Host ""

foreach ($c in $checks) {
  $cmd = Get-Command $c.Name -ErrorAction SilentlyContinue
  if ($cmd) {
    $ver = ''
    try {
      $ver = (& $c.Name --version 2>&1 | Select-Object -First 1)
      if (-not $ver) { $ver = '(версия не определилась)' }
    } catch {
      $ver = '(ошибка запуска)'
    }
    $present.Add("$($c.Name): $ver")
    Write-Host ("  {0,-8} {1}" -f $c.Name, $ver) -ForegroundColor Green
  } else {
    $mark = if ($c.Required) { 'ОБЯЗАТЕЛЕН' } else { 'опционален' }
    $missing.Add("$($c.Name) ($mark)")
    Write-Host ("  {0,-8} нет — {1}" -f $c.Name, $mark) -ForegroundColor Yellow
    Write-Host ("           {0}" -f $c.Hint) -ForegroundColor DarkGray
  }
}

Write-Host ""

# Что это значит для гейта
$goMissing = -not (Get-Command go -ErrorAction SilentlyContinue)
$dockerMissing = -not (Get-Command docker -ErrorAction SilentlyContinue)

if ($goMissing) {
  Write-Host "Без Go гейт не проверяет backend: секция go vet/go test пропускается." -ForegroundColor Yellow
}
if ($dockerMissing) {
  Write-Host "Без Docker гейт не проверяет compose, а база не поднимается." -ForegroundColor Yellow
}
if (-not $goMissing -and -not $dockerMissing) {
  Write-Host "Тулчейн на месте: следующий шаг — каркас API и миграции по EP-001." -ForegroundColor Green
}

Write-Host ""
if ($missing.Count -gt 0) {
  Write-Host "Чего не хватает: $($missing -join ', ')" -ForegroundColor Red
  Write-Host "Инструкция: docs/setup.md"
  exit 1
}

Write-Host "Всё на месте." -ForegroundColor Green
exit 0
