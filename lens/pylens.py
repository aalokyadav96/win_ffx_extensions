import ctypes
from ctypes import wintypes
import time

user32 = ctypes.windll.user32
gdi32 = ctypes.windll.gdi32

# Windows constants
WS_POPUP = 0x80000000
WS_EX_TOPMOST = 0x00000008
WS_EX_LAYERED = 0x00080000
WS_EX_TRANSPARENT = 0x00000020
WS_EX_TOOLWINDOW = 0x00000080

LWA_ALPHA = 0x00000002
SWP_NOACTIVATE = 0x0010
SWP_NOSIZE = 0x0001
SRCCOPY = 0x00CC0020
HALFTONE = 4
PS_SOLID = 0
NULL_BRUSH = 5

WDA_NONE = 0x00000000
WDA_EXCLUDEFROMCAPTURE = 0x00000011

LENS_SIZE = 240
ZOOM = 2.0

# 64-bit safe WNDPROC signature
WNDPROC = ctypes.WINFUNCTYPE(
    ctypes.c_longlong,
    wintypes.HWND,
    wintypes.UINT,
    wintypes.WPARAM,
    wintypes.LPARAM,
)

class WNDCLASSW(ctypes.Structure):
    _fields_ = [
        ("style", wintypes.UINT),
        ("lpfnWndProc", WNDPROC),
        ("cbClsExtra", ctypes.c_int),
        ("cbWndExtra", ctypes.c_int),
        ("hInstance", wintypes.HINSTANCE),
        ("hIcon", wintypes.HICON),
        ("hCursor", wintypes.HCURSOR),
        ("hbrBackground", wintypes.HBRUSH),
        ("lpszMenuName", wintypes.LPCWSTR),
        ("lpszClassName", wintypes.LPCWSTR),
    ]

class POINT(ctypes.Structure):
    _fields_ = [("x", wintypes.LONG), ("y", wintypes.LONG)]

class RECT(ctypes.Structure):
    _fields_ = [
        ("left", wintypes.LONG),
        ("top", wintypes.LONG),
        ("right", wintypes.LONG),
        ("bottom", wintypes.LONG),
    ]

class PAINTSTRUCT(ctypes.Structure):
    _fields_ = [
        ("hdc", wintypes.HDC),
        ("fErase", wintypes.BOOL),
        ("rcPaint", RECT),
        ("fRestore", wintypes.BOOL),
        ("fIncUpdate", wintypes.BOOL),
        ("rgbReserved", wintypes.BYTE * 32),
    ]

# Proper argtypes/restype for 64-bit Windows pointers/handles
user32.DefWindowProcW.argtypes = [wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM]
user32.DefWindowProcW.restype = ctypes.c_longlong

gdi32.CreateEllipticRgn.argtypes = [ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_int]
gdi32.CreateEllipticRgn.restype = wintypes.HRGN

gdi32.StretchBlt.argtypes = [
    wintypes.HDC, ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_int,
    wintypes.HDC, ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_int,
    wintypes.DWORD,
]
gdi32.StretchBlt.restype = wintypes.BOOL

def wnd_proc(hwnd, msg, wparam, lparam):
    WM_PAINT = 0x000F
    WM_DESTROY = 0x0002

    if msg == WM_PAINT:
        ps = PAINTSTRUCT()
        hdc_win = user32.BeginPaint(hwnd, ctypes.byref(ps))
        hdc_scr = user32.GetDC(None)

        pt = POINT()
        user32.GetCursorPos(ctypes.byref(pt))

        src_size = int(LENS_SIZE / ZOOM)
        src_x = pt.x - src_size // 2
        src_y = pt.y - src_size // 2

        gdi32.SetStretchBltMode(hdc_win, HALFTONE)
        gdi32.SetBrushOrgEx(hdc_win, 0, 0, None)
        gdi32.StretchBlt(
            hdc_win, 0, 0, LENS_SIZE, LENS_SIZE,
            hdc_scr, src_x, src_y, src_size, src_size,
            SRCCOPY,
        )

        # Circular border ring
        pen = gdi32.CreatePen(PS_SOLID, 3, 0x00F6823B)  # BGR format
        null_brush = gdi32.GetStockObject(NULL_BRUSH)
        old_pen = gdi32.SelectObject(hdc_win, pen)
        old_brush = gdi32.SelectObject(hdc_win, null_brush)
        gdi32.Ellipse(hdc_win, 1, 1, LENS_SIZE - 1, LENS_SIZE - 1)
        gdi32.SelectObject(hdc_win, old_pen)
        gdi32.SelectObject(hdc_win, old_brush)
        gdi32.DeleteObject(pen)

        user32.ReleaseDC(None, hdc_scr)
        user32.EndPaint(hwnd, ctypes.byref(ps))
        return 0

    elif msg == WM_DESTROY:
        user32.PostQuitMessage(0)
        return 0

    return user32.DefWindowProcW(hwnd, msg, wparam, lparam)

def main():
    hinstance = user32.GetModuleHandleW(None)
    class_name = "PythonCircularMagnifier"
    wndproc_cb = WNDPROC(wnd_proc)

    wc = WNDCLASSW()
    wc.lpfnWndProc = wndproc_cb
    wc.hInstance = hinstance
    wc.lpszClassName = class_name

    user32.RegisterClassW(ctypes.byref(wc))

    ex_style = WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT | WS_EX_TOOLWINDOW
    hwnd = user32.CreateWindowExW(
        ex_style,
        class_name,
        "",
        WS_POPUP,
        0, 0, LENS_SIZE, LENS_SIZE,
        None, None, hinstance, None,
    )

    user32.SetLayeredWindowAttributes(hwnd, 0, 255, LWA_ALPHA)

    rgn = gdi32.CreateEllipticRgn(0, 0, LENS_SIZE, LENS_SIZE)
    user32.SetWindowRgn(hwnd, rgn, True)

    # Best-effort self-capture exclusion (Windows 10 2004+)
    user32.SetWindowDisplayAffinity(hwnd, WDA_EXCLUDEFROMCAPTURE)

    user32.ShowWindow(hwnd, 5)  # SW_SHOW

    msg = wintypes.MSG()
    last_tick = time.perf_counter()

    while True:
        while user32.PeekMessageW(ctypes.byref(msg), None, 0, 0, 1):
            if msg.message == 0x0012:  # WM_QUIT
                return
            user32.TranslateMessage(ctypes.byref(msg))
            user32.DispatchMessageW(ctypes.byref(msg))

        now = time.perf_counter()
        if now - last_tick >= 0.016:  # ~60 Hz
            last_tick = now
            pt = POINT()
            user32.GetCursorPos(ctypes.byref(pt))
            user32.SetWindowPos(
                hwnd, -1,  # HWND_TOPMOST
                pt.x - LENS_SIZE // 2, pt.y - LENS_SIZE // 2,
                LENS_SIZE, LENS_SIZE,
                SWP_NOACTIVATE | SWP_NOSIZE,
            )
            user32.InvalidateRect(hwnd, None, False)

        time.sleep(0.002)

if __name__ == "__main__":
    main()