Go Floating Dock - Advanced Features
====================================

Files:
  floating_taskbar_windows.go       Main dock, existing Win32/Direct2D UI
  advanced_features_windows.go      DWM thumbnail previews, clipboard history,
                                    and native graphical settings window
  floating_taskbar_windows.exe      Windows AMD64 executable

Build (Windows):
  go build -trimpath -o floating_taskbar.exe floating_taskbar_windows.go advanced_features_windows.go

Run:
  floating_taskbar.exe

Usage:
  1. Right-click an empty area of the dock or click GO.
  2. Choose "Dock settings..." for the graphical settings window.
  3. Hover a running app button for about 0.4 seconds to show a live DWM thumbnail.
     Click the thumbnail to activate that window.
  4. Enable "Enable clipboard text history" in Settings to start capturing text.
     Use GO > Clipboard history... or the Settings button to open the history.
  5. Clipboard history is text-only, limited to 25 entries, held in memory only,
     and is disabled by default. It is cleared when the app exits or when capture
     is disabled. It is not written to the config file.

Notes:
  - Explorer's own taskbar remains visible.
  - DWM thumbnails require Desktop Window Manager and may be unavailable for
    minimized, protected, or certain hardware-accelerated windows.
  - Clipboard capture may collect sensitive text copied while enabled. Keep it
    disabled if that is not desired.
  - The app has been cross-compiled for Windows AMD64 and 386. GUI behavior must
    be tested on an actual Windows desktop.