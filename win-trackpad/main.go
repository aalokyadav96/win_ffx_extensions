package main

import (
	"bytes"
	"crypto/rand"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"unsafe"

	"fyne.io/systray"
	"github.com/gorilla/websocket"
	"github.com/mdp/qrterminal/v3"
	"golang.org/x/sys/windows"
)

//go:embed web/*
var embeddedWeb embed.FS

const (
	OpMove   byte = 0x10
	OpClick  byte = 0x11
	OpScroll byte = 0x12
	OpKey    byte = 0x13
	OpText   byte = 0x14
)

var (
	user32        = windows.NewLazySystemDLL("user32.dll")
	procSendInput = user32.NewProc("SendInput")
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseEventMove       = 0x0001
	mouseEventLeftDown   = 0x0002
	mouseEventLeftUp     = 0x0004
	mouseEventRightDown  = 0x0008
	mouseEventRightUp    = 0x0010
	mouseEventMiddleDown = 0x0020
	mouseEventMiddleUp   = 0x0040
	mouseEventWheel      = 0x0800
	mouseEventHWheel     = 0x01000

	keyEventKeyUp   = 0x0002
	keyEventUnicode = 0x0004
)

type mouseInput struct {
	dx          int32
	dy          int32
	mouseData   uint32
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
	_           [8]byte
}

type input struct {
	itype uint32
	_     uint32
	mi    mouseInput
}

type kbdInputUnion struct {
	itype uint32
	_     uint32
	ki    keybdInput
}

func sendMouse(dx, dy int32, data, flags uint32) {
	in := input{
		itype: inputMouse,
		mi: mouseInput{
			dx:        dx,
			dy:        dy,
			mouseData: data,
			dwFlags:   flags,
		},
	}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func sendKey(vk uint16) {
	inputs := [2]kbdInputUnion{
		{itype: inputKeyboard, ki: keybdInput{wVk: vk}},
		{itype: inputKeyboard, ki: keybdInput{wVk: vk, dwFlags: keyEventKeyUp}},
	}
	procSendInput.Call(2, uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
}

func sendUnicodeText(s string) {
	for _, r := range s {
		if r == '\n' {
			sendKey(0x0D)
			continue
		}
		code := uint16(r)
		inputs := [2]kbdInputUnion{
			{itype: inputKeyboard, ki: keybdInput{wScan: code, dwFlags: keyEventUnicode}},
			{itype: inputKeyboard, ki: keybdInput{wScan: code, dwFlags: keyEventUnicode | keyEventKeyUp}},
		}
		procSendInput.Call(2, uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	}
}

var (
	sessionToken string
	pairingURL   string
	upgrader     = websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
)

func generateToken() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "localdev"
	}
	return hex.EncodeToString(b)
}

func handleWS(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("token") != sessionToken {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	for {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			break
		}
		if msgType != websocket.BinaryMessage || len(data) == 0 {
			continue
		}

		switch data[0] {
		case OpMove:
			if len(data) >= 5 {
				dx := int16(binary.BigEndian.Uint16(data[1:3]))
				dy := int16(binary.BigEndian.Uint16(data[3:5]))
				sendMouse(int32(dx), int32(dy), 0, mouseEventMove)
			}
		case OpClick:
			if len(data) >= 3 {
				btn, action := data[1], data[2]
				var downFlag, upFlag uint32
				switch btn {
				case 1:
					downFlag, upFlag = mouseEventLeftDown, mouseEventLeftUp
				case 2:
					downFlag, upFlag = mouseEventRightDown, mouseEventRightUp
				case 3:
					downFlag, upFlag = mouseEventMiddleDown, mouseEventMiddleUp
				}
				switch action {
				case 0:
					sendMouse(0, 0, 0, downFlag)
					sendMouse(0, 0, 0, upFlag)
				case 1:
					sendMouse(0, 0, 0, downFlag)
				case 2:
					sendMouse(0, 0, 0, upFlag)
				}
			}
		case OpScroll:
			if len(data) >= 5 {
				dx := int16(binary.BigEndian.Uint16(data[1:3]))
				dy := int16(binary.BigEndian.Uint16(data[3:5]))
				if dy != 0 {
					sendMouse(0, 0, uint32(int32(dy)), mouseEventWheel)
				}
				if dx != 0 {
					sendMouse(0, 0, uint32(int32(dx)), mouseEventHWheel)
				}
			}
		case OpKey:
			if len(data) >= 3 {
				vk := binary.BigEndian.Uint16(data[1:3])
				sendKey(vk)
			}
		case OpText:
			if len(data) > 1 {
				sendUnicodeText(string(data[1:]))
			}
		}
	}
}

func getLocalIP() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "localhost"
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

func printQR(url string) {
	fmt.Println("\n========================================")
	fmt.Println("Scan QR code with your phone:")
	fmt.Println(url)
	fmt.Println("========================================")
	qrterminal.GenerateHalfBlock(url, qrterminal.L, os.Stdout)
}

func startServer(port int) {
	webFS, err := fs.Sub(embeddedWeb, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(webFS)))
	mux.HandleFunc("/ws", handleWS)

	addr := fmt.Sprintf(":%d", port)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

func onReady() {
	systray.SetIcon(makeTrayIcon())
	systray.SetTitle("Remote Trackpad")
	systray.SetTooltip("Win Trackpad (" + pairingURL + ")")

	mURL := systray.AddMenuItem(pairingURL, "Pairing URL")
	mURL.Disable()
	systray.AddSeparator()

	mOpen := systray.AddMenuItem("Open in Browser", "Open trackpad locally")
	mCopy := systray.AddMenuItem("Copy Pairing URL", "Copy URL to Windows clipboard")
	mQR := systray.AddMenuItem("Print QR in Console", "Re-print QR code to stdout")
	systray.AddSeparator()
	mQuit := systray.AddMenuItem("Quit", "Stop server and exit")

	go func() {
		for {
			select {
			case <-mOpen.ClickedCh:
				_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", pairingURL).Start()
			case <-mCopy.ClickedCh:
				cmd := exec.Command("clip")
				cmd.Stdin = bytes.NewBufferString(pairingURL)
				_ = cmd.Run()
			case <-mQR.ClickedCh:
				printQR(pairingURL)
			case <-mQuit.ClickedCh:
				systray.Quit()
			}
		}
	}()
}

func onExit() {
	os.Exit(0)
}

// makeTrayIcon generates a 16x16 32-bit RGBA blue square .ico in memory (no external .ico file required).
func makeTrayIcon() []byte {
	const w, h = 16, 16
	header := []byte{
		0, 0, // reserved
		1, 0, // type: 1 = ICO
		1, 0, // count: 1 image
		w, h, // width, height
		0, 0, // palette, reserved
		1, 0, // color planes
		32, 0, // bits per pixel
	}
	imgSize := uint32(40 + (w * h * 4) + (h * 4)) // BITMAPINFOHEADER + XOR mask + AND mask
	dirEntry := make([]byte, 8)
	binary.LittleEndian.PutUint32(dirEntry[0:4], imgSize)
	binary.LittleEndian.PutUint32(dirEntry[4:8], 22) // offset = 6 + 16

	bmpHeader := make([]byte, 40)
	binary.LittleEndian.PutUint32(bmpHeader[0:4], 40)
	binary.LittleEndian.PutUint32(bmpHeader[4:8], w)
	binary.LittleEndian.PutUint32(bmpHeader[8:12], h*2)
	binary.LittleEndian.PutUint16(bmpHeader[12:14], 1)
	binary.LittleEndian.PutUint16(bmpHeader[14:16], 32)

	var buf bytes.Buffer
	buf.Write(header)
	buf.Write(dirEntry)
	buf.Write(bmpHeader)

	// BGRA pixels (bright blue #3B82F6 with dark border)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x == 0 || y == 0 || x == w-1 || y == h-1 {
				buf.Write([]byte{0x35, 0x2a, 0x25, 0xff})
			} else {
				buf.Write([]byte{0xf6, 0x82, 0x3b, 0xff})
			}
		}
	}
	// AND mask (all 0s for full alpha control)
	buf.Write(make([]byte, h*4))
	return buf.Bytes()
}

func main() {
	port := 8080
	sessionToken = generateToken()
	ip := getLocalIP()
	pairingURL = fmt.Sprintf("http://%s:%d/?token=%s", ip, port, sessionToken)

	printQR(pairingURL)
	go startServer(port)

	systray.Run(onReady, onExit)
}
