# Windows Screen Stream

A Windows-only screen streaming server using FFmpeg `gdigrab`, H.264 and fragmented MP4. The web UI is embedded into the Go executable.

## Requirements

- Windows 10/11
- Go 1.21 or newer
- FFmpeg build with `gdigrab` and `libx264`
- `ffmpeg.exe` available on `PATH`

Check FFmpeg:

```powershell
ffmpeg -hide_banner -devices
ffmpeg -hide_banner -encoders | findstr libx264
```

## Run

From this folder:

```powershell
go run .
```

Or build a single executable:

```powershell
go build -trimpath -ldflags="-s -w" -o screen-stream.exe .
.\screen-stream.exe
```

Open `http://localhost:8090`. Other devices on your LAN can use the LAN URL printed by the server.

## Configuration

Environment variables:

| Variable | Default | Meaning |
|---|---|---|
| `STREAM_ADDR` | `:8090` | HTTP listen address |
| `STREAM_PASSWORD` | empty | Optional HTTP Basic password; username is `viewer` |

PowerShell example:

```powershell
$env:STREAM_PASSWORD = "choose-a-long-password"
$env:STREAM_ADDR = ":8090"
.\screen-stream.exe
```

**Security:** Without `STREAM_PASSWORD`, anyone who can reach the server can view the screen. Basic authentication over plain HTTP does not encrypt traffic. Use this only on a trusted LAN, or put it behind HTTPS/VPN. Do not expose this server directly to the public internet.

## Runtime status

Visit `/api/status` to inspect the active capture, viewer count, uptime, and encoder readiness:

```powershell
Invoke-RestMethod http://localhost:8090/api/status
```

The browser UI polls this endpoint every three seconds. It requires the same authentication as `/stream` when `STREAM_PASSWORD` is configured.

## Troubleshooting

- If the page loads but remains on `Waiting for stream data`, verify that `ffmpeg.exe -hide_banner -devices` is usable and that desktop capture is permitted by Windows.
- The browser reconnect delay grows from 1 second to 15 seconds while FFmpeg or the network is unavailable.
- Chromium/Chrome and Edge provide the most reliable playback for this fragmented-MP4 implementation.
- Changing FPS or scale restarts capture for all current viewers and the configuration becomes the server-wide active setting.

## Notes

- The server has one active capture configuration at a time. If a viewer changes FPS or scale, that configuration becomes active for all viewers.
- Slow viewers are disconnected rather than being sent incomplete MP4 byte sequences.
- FFmpeg is restarted automatically after an unexpected exit while viewers remain connected.
- The browser's native MP4 playback support varies. Current Chromium-based browsers are the intended target.
- This version intentionally uses Windows `gdigrab`; it is not cross-platform.
