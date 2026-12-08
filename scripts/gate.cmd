@echo off
rem Обёртка над гейтом для Windows без PowerShell 7 или при запрете на запуск скриптов.
rem Запускает gate.ps1 в Windows PowerShell с обходом политики выполнения на один процесс.
rem   scripts\gate.cmd
rem   scripts\gate.cmd -SkipDocker
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0gate.ps1" %*
exit /b %ERRORLEVEL%
