# Windows / Firefox Extensions

A collection of small Windows utilities and browser extensions built as experiments and desktop companions.

## Projects

| Project | Description | Status |
|---|---|---|
| [`gomag`](gomag/) | A working desktop magnifier implemented in Go. | Working |
| [`lens`](lens/) | Firefox extension and supporting Python scripts for lens-style functionality. | Working |
| [`netfireawall`](netfireawall/) | Experimental network-cut utility using Windows networking APIs. | Half-baked |
| [`Quickball`](Quickball/) | A Windows implementation inspired by Xiaomi's Quick Ball floating control menu. | Working |
| [`screenShare`](screenShare/) | GDI-based, scanline screen sharing utility. | Working |
| [`taskbar`](taskbar/) | A feature-rich alternative or companion to the Windows Explorer taskbar. | Working |
| [`win-trackpad`](win-trackpad/) | Use a phone as a wireless Windows mouse and trackpad. | Working |
| [`windows-screen-stream`](windows-screen-stream/) | TCP socket-based direct screen streaming with multiple features. | Working, but janky |
| [`window-cover_halfbaked`](window-cover_halfbaked/) | Colour-inverted desktop overlay/lens experiment. | Incomplete |

## Repository layout

Many projects include numbered versions (such as `v1`, `v2`, or `v3`) that document the evolution of the implementation. The latest/main copy is usually at the project root.

## Building

Windows build scripts are provided in many project directories as `build.bat`. Open a project directory and run:

```bat
build.bat
```

Requirements vary by project. Check the project directory for source and version-specific dependencies before building.