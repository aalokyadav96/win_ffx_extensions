# Win Trackpad

Use a phone or tablet browser as a wireless mouse and trackpad for Windows.

## Features

- Relative mouse movement
- Left, right, and middle mouse actions
- Vertical and horizontal scrolling
- Keyboard key and text input
- Token-authenticated WebSocket connection
- Pairing URL and QR code shown at startup
- System tray controls

## Requirements

- Windows
- Go toolchain
- Both devices connected to the same network

## Dependencies

The Go module uses system tray, WebSocket, and QR-code libraries from the module dependencies.

## Build

```bat
build.bat
```

The build produces `win-trackpad.exe`.

## Run

```bat
win-trackpad.exe
```

Open the printed pairing URL on the phone or scan the QR code. The server uses port `8080`.

## Security

The URL contains a randomly generated session token. Keep the pairing URL private and use the tool only on trusted networks.
