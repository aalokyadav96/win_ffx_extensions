go build -ldflags="-s -w" -o win-trackpad.exe .


@REM no console window
@REM go build -ldflags="-s -w -H windowsgui" -o win-trackpad-tray.exe .