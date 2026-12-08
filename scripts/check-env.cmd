@echo off
rem Обёртка над проверкой окружения для Windows без PowerShell 7 или при запрете на запуск скриптов.
rem   scripts\check-env.cmd
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0check-env.ps1" %*
exit /b %ERRORLEVEL%
