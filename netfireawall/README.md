# Net Firewall

An experimental Windows network-monitoring and blocking utility with a local web interface and HTTP proxy.

## Features

- Displays TCP and UDP connections by process
- Resolves remote addresses and reverse-DNS names
- Records URLs observed through the proxy
- Supports application, IP, and host/URL blocking rules
- Provides a browser-based management interface
- Includes a basic command-line interface

## Requirements

- Windows
- Go toolchain
- Access to local network/process information

## Build

```bat
build.bat
```

The build produces `appfirewall.exe`.

## Run

```bat
appfirewall.exe
```

Open:

- Web UI: `http://127.0.0.1:8080`
- Proxy: `127.0.0.1:8888`

In Firefox, manual HTTP/HTTPS proxy settings can point to `127.0.0.1:8888` to capture and control proxy traffic.

## Status

This is an experimental utility with partial blocking behavior. Test rules carefully and do not treat it as a replacement for Windows Firewall or a production security product.
