# Window Cover (Half-baked)

A small Windows experiment that creates a cursor-following overlay and displays an inverted copy of the desktop beneath it.

## Behavior

- Follows the mouse cursor
- Shows a 320 × 220 colour-inverted lens
- Uses a topmost Win32 window
- Excludes the lens window from desktop capture on supported Windows 10/11 builds
- Press **Escape** to exit

## Requirements

- Windows 10 build 2004 or newer for capture exclusion
- Go toolchain

## Build

```bat
build.bat
```

The build produces `winlens.exe`.

## Run

```bat
winlens.exe
```

## Status

This is an incomplete experiment. It has no tray menu or normal close control beyond the Escape key.
