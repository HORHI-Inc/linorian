#requires -Version 5.1
# Проверка относительных ссылок в markdown-документации.
# Внешние ссылки (http, mailto), якоря и ссылки внутри code-блоков не проверяются.
# Поддерживаются обычные пути, пути в угловых скобках (<...>) и URL-кодирование (%20).
#
#   pwsh -File scripts/check-docs.ps1

[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$exclude = @('*\.git\*', '*\node_modules\*', '*\dist\*', '*\build\*', '*\bin\*', '*\obj\*')
# Worktree воркеров лежат в <корень>\wt и в проверку не входят. Отделяем по
# префиксу пути, а не по подстроке: иначе гейт внутри wt\<часть> исключил бы
# все свои же файлы и «проверил» ноль ссылок.
$worktrees = (Join-Path $root 'wt') + [IO.Path]::DirectorySeparatorChar
$linkPattern = '\[[^\]]*\]\(\s*(?:<([^>]+)>|([^)\s]+))(?:\s+"[^"]*")?\s*\)'

$files = Get-ChildItem -LiteralPath $root -Recurse -Filter *.md -File -ErrorAction SilentlyContinue |
  Where-Object {
    $p = $_.FullName
    -not $p.StartsWith($worktrees, [StringComparison]::OrdinalIgnoreCase) -and
    -not ($exclude | Where-Object { $p -like $_ })
  }

$broken = New-Object System.Collections.Generic.List[string]
$checked = 0

foreach ($file in $files) {
  $lines = Get-Content -LiteralPath $file.FullName -Encoding UTF8
  $inFence = $false
  for ($i = 0; $i -lt $lines.Count; $i++) {
    $line = $lines[$i]
    if ($line -match '^\s*(```|~~~)') { $inFence = -not $inFence; continue }
    if ($inFence) { continue }

    foreach ($m in [regex]::Matches($line, $linkPattern)) {
      if ($m.Groups[1].Success) { $target = $m.Groups[1].Value } else { $target = $m.Groups[2].Value }
      if ($target -match '^(https?:|mailto:|#|//)') { continue }
      $path = ($target -split '#')[0]
      if (-not $path) { continue }
      try { $path = [System.Uri]::UnescapeDataString($path) } catch { }
      $checked++
      $resolved = Join-Path $file.DirectoryName $path
      try { $resolved = [System.IO.Path]::GetFullPath($resolved) } catch { }
      if (-not (Test-Path -LiteralPath $resolved)) {
        $rel = $file.FullName.Substring($root.Length).TrimStart('\')
        $broken.Add("${rel}:$($i + 1) -> $target")
      }
    }
  }
}

if ($broken.Count -gt 0) {
  Write-Host "Битые ссылки в документации:" -ForegroundColor Red
  foreach ($b in $broken) { Write-Host "  - $b" -ForegroundColor Red }
  Write-Host "Проверено ссылок: $checked, битых: $($broken.Count)" -ForegroundColor Yellow
  exit 1
}

Write-Host "Ссылки в порядке: проверено $checked в $($files.Count) файлах." -ForegroundColor Green
exit 0
