# Quickball

A Windows floating Quick-Ball-style launcher implemented with native Win32 APIs.

## Features

- Movable floating control ball
- Multi-page expandable action menu
- Configurable applications, folders, URLs, and system actions
- Clipboard, media, volume, and lock-screen actions
- Animated appearance and hover tooltips

## Configuration

Edit `config.json` to customize the pages and action positions.

Supported action types include:

- `app`
- `url`
- `folder`
- `media`
- `volume`
- `lock`
- `clipboard`
- `page_next`
- `quit`

Replace example paths and application commands with values valid on your system.

## Requirements

- Windows
- Go toolchain

## Build

```bat
build.bat
```

The build produces `Quickball.exe`.

## Run

```bat
Quickball.exe
```

The executable loads `config.json` from the working directory. Keep the file beside the executable if no embedded fallback is present.
