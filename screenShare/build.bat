@echo off
setlocal

if not exist "go.mod" (
    echo Initializing go.mod...
    go mod init scanline-share
)

echo Building scanline-share.exe...
set GOOS=windows
set GOARCH=amd64
go build -ldflags="-s -w" -o scanline-share.exe main.go

if %ERRORLEVEL% NEQ 0 (
    echo Build failed!
    exit /b %ERRORLEVEL%
)

echo Build succeeded: scanline-share.exe
echo Run scanline-share.exe and open http://localhost:8090