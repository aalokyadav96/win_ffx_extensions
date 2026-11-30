@echo off
setlocal

cd /d "%~dp0"

where go >nul 2>&1
if errorlevel 1 (
    echo Go compiler was not found in PATH.
    exit /b 1
)

echo Building Quickball.exe...
go build -ldflags "-H windowsgui" -o Quickball.exe .
if errorlevel 1 (
    echo.
    echo Build failed.
    exit /b 1
)

echo.
echo Build complete: %~dp0Quickball.exe
exit /b 0
