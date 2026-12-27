package templates

import (
	"embed"
	"io/fs"
)

//go:embed files/**
var embedded embed.FS

func Files() (fs.FS, error) {
	return fs.Sub(embedded, "files/compose")
}
