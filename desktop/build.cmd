@echo off
setlocal EnableExtensions
cd /d "%~dp0"
title proxkube Desktop bauen

set "DOTNET=%ProgramFiles%\dotnet\dotnet.exe"
if not exist "%DOTNET%" set "DOTNET=dotnet"

call :hassdk
if "%HASSDK%"=="1" goto build

echo.
echo  Es ist kein .NET SDK installiert (nur die Laufzeit) - das SDK wird zum Bauen gebraucht.
echo.
where winget >nul 2>nul
if %errorlevel% neq 0 goto manual
choice /c JN /m " .NET 10 SDK jetzt automatisch per winget installieren"
if %errorlevel% neq 1 goto manual
winget install --id Microsoft.DotNet.SDK.10 -e --source winget --accept-package-agreements --accept-source-agreements
set "DOTNET=%ProgramFiles%\dotnet\dotnet.exe"
call :hassdk
if "%HASSDK%"=="1" goto build
echo.
echo  SDK wurde installiert, ist aber in diesem Fenster noch nicht sichtbar.
echo  Bitte build.cmd einfach noch einmal starten.
pause
exit /b 1

:manual
echo.
echo  Bitte das .NET SDK installieren (8 oder neuer, empfohlen 10) - ausserdem Go fuer proxkube.exe:
echo    https://dotnet.microsoft.com/download
echo  oder:  winget install Microsoft.DotNet.SDK.10
echo  Danach build.cmd erneut starten.
echo.
pause
exit /b 1

:build
echo.
echo  === proxkube Desktop wird gebaut (Release, x64, eigenstaendig) ===
echo.
if exist "%~dp0out\ProxkubeDesktop.exe" del /q "%~dp0out\ProxkubeDesktop.exe" >nul 2>nul
rem alte Zwischenstaende entfernen
if exist "ProxkubeDesktop\obj" rmdir /s /q "ProxkubeDesktop\obj"
if exist "ProxkubeDesktop\bin" rmdir /s /q "ProxkubeDesktop\bin"
echo  --- Engine: proxkube.exe (aus diesem Repo, braucht Go), kubectl.exe, helm.exe ---
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0fetch-engine.ps1" -Version local
if %errorlevel% neq 0 goto failed
"%DOTNET%" publish "ProxkubeDesktop\ProxkubeDesktop.csproj" -c Release -r win-x64 -p:Platform=x64 --self-contained true -o "%~dp0out"
rem dotnet liefert teils negative Exitcodes -> auf ungleich 0 pruefen
if %errorlevel% neq 0 goto failed
if not exist "%~dp0out\ProxkubeDesktop.exe" goto failed

echo.
echo  Fertig:  %~dp0out\ProxkubeDesktop.exe
echo.
choice /c JN /m " Jetzt starten"
if %errorlevel% neq 1 exit /b 0
start "" "%~dp0out\ProxkubeDesktop.exe"
exit /b 0

:failed
echo.
echo  *** Build fehlgeschlagen - Ausgabe oben pruefen (oder an Claude schicken). ***
pause
exit /b 1

:hassdk
set "HASSDK=0"
"%DOTNET%" --list-sdks 2>nul | findstr /r "[0-9]" >nul && set "HASSDK=1"
exit /b 0
