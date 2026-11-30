# GoMag

A desktop magnifier for Windows with a cursor-following lens and configurable zoom.

## Features

- Adjustable lens size and magnification
- Multiple lens shapes
- Grayscale and inverted-color filters
- Brightness and opacity controls
- Topmost, draggable/detached lens modes
- System tray menu and global hotkeys

## Requirements

- Windows
- Go toolchain

## Build

```bat
build.bat
```

The build produces `magnifier.exe`.

## Run

```bat
magnifier.exe
```

Use the system tray icon for settings and commands. Global hotkeys are displayed or grouped in the tray menu implementation.

## Files

- `main.go` — Win32/GDI magnifier implementation
- `build.bat` — Windows GUI executable build script
- `v1/` through `v4/` — earlier implementation versions
