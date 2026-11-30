# Lens

A Firefox magnifier extension with a supporting native Windows/Python prototype.

## Components

- `manifest.json` and `background.js` — Firefox extension manifest and toolbar behavior
- `content.js` — circular magnifier injected into web pages
- `pylens.py` — standalone Windows desktop magnifier prototype using Win32 and GDI

## Firefox Extension

1. Open `about:debugging#/runtime/this-firefox` in Firefox.
2. Choose **Load Temporary Add-on**.
3. Select `manifest.json` from this folder.
4. Use the toolbar button to toggle the magnifier.

## Python Prototype

```powershell
python pylens.py
```

The prototype uses Windows APIs through `ctypes`, so it is intended to run on Windows.

## Controls

The content-script magnifier supports mouse positioning plus wheel adjustments:

- **Alt/Ctrl + wheel**: zoom
- **Shift + wheel**: lens size
