#requires -Version 5.1
# Смоук-тест API LINORIAN на поднятом стенде: вход, деревья, участники, приглашения, права.
# Требует запущенного API и подготовленной базы (миграции применены).
#
#   pwsh -File scripts/smoke.ps1
#   pwsh -File scripts/smoke.ps1 -BaseUrl http://127.0.0.1:8090
#
# Скрипт создаёт тестовые учётные записи и дерево, проверяет коды ответов и
# удаляет дерево в конце. Персональные данные не используются: адреса и имена
# синтетические.

[CmdletBinding()]
param(
  [string]$BaseUrl = 'http://127.0.0.1:8090'
)

$ErrorActionPreference = 'Stop'
$api = "$BaseUrl/api/v1"
$stamp = Get-Date -Format 'HHmmss'
$ownerEmail = "owner+$stamp@example.test"
$guestEmail = "guest+$stamp@example.test"
$password = 'CorrectHorseBattery1'
$failures = New-Object System.Collections.Generic.List[string]

function Step([string]$name, [scriptblock]$action) {
  try {
    & $action
    Write-Host "   ok  $name" -ForegroundColor Green
  } catch {
    $failures.Add("${name}: $($_.Exception.Message)")
    Write-Host "   FAIL $name — $($_.Exception.Message)" -ForegroundColor Red
  }
}

function Post([string]$uri, $body, $session) {
  $params = @{ Uri = $uri; Method = 'Post'; UseBasicParsing = $true }
  if ($null -ne $body) { $params.Body = ($body | ConvertTo-Json); $params.ContentType = 'application/json' }
  if ($session) { $params.WebSession = $session }
  Invoke-WebRequest @params
}

function Patch([string]$uri, $body, $session) {
  $params = @{ Uri = $uri; Method = 'Patch'; UseBasicParsing = $true }
  if ($null -ne $body) { $params.Body = ($body | ConvertTo-Json); $params.ContentType = 'application/json' }
  if ($session) { $params.WebSession = $session }
  Invoke-WebRequest @params
}

function Get([string]$uri, $session) {
  $params = @{ Uri = $uri; UseBasicParsing = $true }
  if ($session) { $params.WebSession = $session }
  Invoke-WebRequest @params
}

function ExpectStatus([int]$expected, [scriptblock]$action) {
  try {
    $response = & $action
    if ([int]$response.StatusCode -ne $expected) {
      throw "получили $([int]$response.StatusCode), хотим $expected"
    }
    return $response
  } catch {
    $code = 0
    if ($_.Exception.Response) { $code = [int]$_.Exception.Response.StatusCode }
    if ($code -eq $expected) { return $null }
    throw
  }
}

$owner = New-Object Microsoft.PowerShell.Commands.WebRequestSession
$guest = New-Object Microsoft.PowerShell.Commands.WebRequestSession
$treeId = $null

Step 'healthz' {
  $health = Get "$BaseUrl/healthz"
  if ([int]$health.StatusCode -ne 200) { throw "статус $($health.StatusCode)" }
  if ($health.Content -notmatch '"status":"ok"') { throw "ответ: $($health.Content)" }
}

Step 'регистрация владельца' {
  ExpectStatus 201 { Post "$api/auth/register" @{ email = $ownerEmail; password = $password; displayName = 'Владелец' } $null } | Out-Null
}

Step 'вход владельца и cookie' {
  ExpectStatus 200 { Post "$api/auth/login" @{ email = $ownerEmail; password = $password } $owner } | Out-Null
  if ($owner.Cookies.GetCookies($BaseUrl).Count -lt 1) { throw 'cookie сессии не выставлена' }
}

Step 'текущий пользователь' {
  $me = Get "$api/users/me" $owner
  if ($me.Content -notmatch [regex]::Escape($ownerEmail)) { throw "ответ: $($me.Content)" }
}

Step 'создание дерева' {
  $tree = ExpectStatus 201 { Post "$api/trees" @{ name = 'Смоук-дерево' } $owner }
  $script:treeId = ($tree.Content | ConvertFrom-Json).id
  if (-not $script:treeId) { throw 'в ответе нет id дерева' }
}

Step 'список деревьев содержит созданное' {
  $list = Get "$api/trees" $owner
  if ($list.Content -notmatch [regex]::Escape($script:treeId)) { throw 'дерева нет в списке' }
}

Step 'создатель — tree_admin' {
  $members = (Get "$api/trees/$script:treeId/members" $owner).Content | ConvertFrom-Json
  $role = ($members.members | Where-Object { $_.role -eq 'tree_admin' } | Select-Object -First 1).role
  if (-not $role) { throw "нет tree_admin: $($members | ConvertTo-Json -Compress)" }
}

Step 'персона: создание и карточка' {
  $first = ExpectStatus 201 { Post "$api/trees/$script:treeId/persons" @{
      name = @{ given = 'Михаил'; surname = 'Романов'; patronymic = 'Фёдорович'; kind = 'birth' }
      sex = 'male'; livingStatus = 'deceased'
    } $owner }
  $script:person1 = ($first.Content | ConvertFrom-Json).id
  $second = ExpectStatus 201 { Post "$api/trees/$script:treeId/persons" @{
      name = @{ given = 'Алексей'; surname = 'Романов'; patronymic = 'Михайлович'; kind = 'birth' }
      sex = 'male'; livingStatus = 'deceased'
    } $owner }
  $script:person2 = ($second.Content | ConvertFrom-Json).id
  if (-not $script:person1 -or -not $script:person2) { throw 'в ответе нет id персоны' }
  $detail = Get "$api/persons/$script:person1" $owner
  if ($detail.Content -notmatch 'Романов') { throw "карточка без имени: $($detail.Content)" }
}

Step 'имя: вариант и предпочтение' {
  $name = ExpectStatus 201 { Post "$api/persons/$script:person1/names" @{
      kind = 'alias'; given = 'Михаил'; surname = 'Романов-Юрьев'
    } $owner }
  if (-not ($name.Content | ConvertFrom-Json).id) { throw 'имя не создано' }
}

Step 'союз и связь родитель–ребёнок' {
  ExpectStatus 201 { Post "$api/trees/$script:treeId/family-unions" @{
      kind = 'marriage'; status = 'current'
      partners = @(@{ personId = $script:person1 }, @{ personId = $script:person2 })
    } $owner } | Out-Null
  ExpectStatus 201 { Post "$api/trees/$script:treeId/parent-child-links" @{
      parentId = $script:person1; childId = $script:person2; kind = 'biological'; certainty = 'confirmed'
    } $owner } | Out-Null
}

Step 'событие с датой и участником' {
  $event = ExpectStatus 201 { Post "$api/trees/$script:treeId/events" @{
      kind = 'birth'
      date = @{ raw = '12 июля 1596'; calendar = 'julian'; precision = 'day'; qualifier = 'exact' }
      placeText = 'Москва'
      participants = @(@{ personId = $script:person1; role = 'subject' })
    } $owner }
  if (-not ($event.Content | ConvertFrom-Json).id) { throw 'событие не создано' }
}

Step 'поиск по имени' {
  $hits = Get "$api/trees/$script:treeId/search?q=%D0%A0%D0%BE%D0%BC%D0%B0%D0%BD%D0%BE%D0%B2" $owner
  if ($hits.Content -notmatch $script:person1) { throw "поиск не нашёл персону: $($hits.Content)" }
}

Step 'срез графа' {
  $graph = Get "$api/trees/$script:treeId/graph?centerPersonId=$script:person1&ancestorDepth=2&descendantDepth=2" $owner
  if ($graph.Content -notmatch $script:person2) { throw 'граф не содержит связанную персону' }
}

Step 'история изменений' {
  $revisions = Get "$api/trees/$script:treeId/revisions?entityType=person&entityId=$script:person1" $owner
  if ($revisions.Content -notmatch 'create') { throw "нет записи истории: $($revisions.Content)" }
}

Step 'приглашение и принятие' {
  $invite = ExpectStatus 201 { Post "$api/trees/$script:treeId/invitations" @{ email = $guestEmail; role = 'editor' } $owner }
  $token = ($invite.Content | ConvertFrom-Json).token
  if (-not $token) { throw 'в ответе нет токена' }
  ExpectStatus 201 { Post "$api/auth/register" @{ email = $guestEmail; password = $password; displayName = 'Гость' } $null } | Out-Null
  ExpectStatus 200 { Post "$api/auth/login" @{ email = $guestEmail; password = $password } $guest } | Out-Null
  ExpectStatus 200 { Post "$api/invitations/$token/accept" $null $guest } | Out-Null
  $members = (Get "$api/trees/$script:treeId/members" $owner).Content | ConvertFrom-Json
  if (-not ($members.members | Where-Object { $_.role -eq 'editor' })) { throw 'участник с ролью editor не появился' }
}

Step 'editor не может переименовать дерево (403)' {
  try {
    Patch "$api/trees/$script:treeId" @{ name = 'нельзя' } $guest | Out-Null
    throw 'редактор смог переименовать дерево'
  } catch {
    if ([int]$_.Exception.Response.StatusCode -ne 403) { throw }
  }
}

Step 'без сессии — 401' {
  $anon = New-Object Microsoft.PowerShell.Commands.WebRequestSession
  try {
    Get "$api/trees/$script:treeId" $anon | Out-Null
    throw 'анонимный запрос прошёл'
  } catch {
    if ([int]$_.Exception.Response.StatusCode -ne 401) { throw }
  }
}

Step 'удаление дерева владельцем' {
  if ($script:treeId) {
    Invoke-WebRequest -Uri "$api/trees/$script:treeId" -Method Delete -WebSession $owner -UseBasicParsing | Out-Null
  }
}

Write-Host ''
if ($failures.Count -gt 0) {
  Write-Host 'Смоук провален:' -ForegroundColor Red
  foreach ($f in $failures) { Write-Host "  - $f" -ForegroundColor Red }
  exit 1
}
Write-Host 'Смоук пройден.' -ForegroundColor Green
exit 0
