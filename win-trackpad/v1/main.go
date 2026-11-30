package main

import (
	"embed"
	"encoding/binary"
	"fmt"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"unsafe"

	"github.com/gorilla/websocket"
	"golang.org/x/sys/windows"
)

//go:embed web/*
var embeddedWeb embed.FS

// Binary packet opcodes (Phone -> Windows)
const (
	OpMove   byte = 0x10 // [0x10][dx: int16][dy: int16]
	OpClick  byte = 0x11 // [0x11][btn: uint8][action: uint8] (btn: 1=left, 2=right, 3=mid; action: 0=click, 1=down, 2=up)
	OpScroll byte = 0x12 // [0x12][dx: int16][dy: int16]
	OpKey    byte = 0x13 // [0x13][vk: uint16]
	OpText   byte = 0x14 // [0x14][utf8 bytes...]
)

// Win32 SendInput structures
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
	_           [8]byte // union padding to match MOUSEINPUT size (32 bytes on 64-bit)
}

type input struct {
	itype uint32
	_     uint32 // 64-bit alignment padding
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
			sendKey(0x0D) // VK_RETURN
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

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

func handleWS(w http.ResponseWriter, r *http.Request) {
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
				case 0: // Full click
					sendMouse(0, 0, 0, downFlag)
					sendMouse(0, 0, 0, upFlag)
				case 1: // Press down (drag start)
					sendMouse(0, 0, 0, downFlag)
				case 2: // Release (drag end)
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

func main() {
	webFS, err := fs.Sub(embeddedWeb, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(webFS)))
	mux.HandleFunc("/ws", handleWS)

	port := 8080
	ip := getLocalIP()
	fmt.Printf("Trackpad server running!\nOpen on your phone: http://%s:%d\n", ip, port)
	_ = math.Abs(0) // keeps math import handy if needed
	log.Fatal(http.ListenAndServe(fmt.Sprintf(":%d", port), mux))
}