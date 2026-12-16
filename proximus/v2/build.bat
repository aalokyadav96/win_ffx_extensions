@echo off
setlocal

set APP_NAME=goproxy-bridge.exe
set MODULE_NAME=goproxy-bridge

:: Ensure Go is installed
where go >nul 2>nul
if %errorlevel% neq 0 (
    echo [ERROR] Go is not installed or not in PATH.
    pause
    exit /b 1
)

:: Initialize go.mod if missing
if not exist go.mod (
    echo [INFO] Initializing go.mod...
    go mod init %MODULE_NAME%
)

:: Verify required files exist
if not exist main.go (
    echo [ERROR] main.go not found in current directory.
    pause
    exit /b 1
)
if not exist index.html (
    echo [ERROR] index.html not found in current directory.
    pause
    exit /b 1
)

:: Build standalone pure-Go Windows executable
:: Add "-H windowsgui" inside -ldflags if you want to hide the console window on launch
set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64

echo [INFO] Building %APP_NAME%...
go build -trimpath -ldflags="-s -w" -o %APP_NAME% .

if %errorlevel% neq 0 (
    echo [ERROR] Build failed.
    pause
    exit /b 1
)

echo [SUCCESS] Built %APP_NAME% successfully.
pause