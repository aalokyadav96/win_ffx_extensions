# Screen Share

A GDI/FFmpeg-based Windows screen streaming server that serves an embedded browser UI.

## Requirements

- Windows
- Go toolchain
- FFmpeg on `PATH`, with `gdigrab` and H.264 support

Verify FFmpeg:

```powershell
ffmpeg -hide_banner -devices
ffmpeg -hide_banner -encoders | findstr libx264
```

## Build

```bat
build.bat
```

The build produces `scanline-share.exe`.

## Run

```bat
scanline-share.exe
```

Open `http://localhost:8090`. The server also prints LAN addresses at startup.

## Web UI

The browser assets in `web/` are embedded into the executable. The server uses HTTP chunked media delivery and is intended primarily for local or trusted-network use.

## Security

Do not expose the stream to untrusted networks. There is no authentication or encryption in this implementation.
