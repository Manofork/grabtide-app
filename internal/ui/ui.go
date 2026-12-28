// Package ui holds the pages shown in the app windows.
package ui

import (
	"embed"
	"io/fs"
)

//go:embed web
var web embed.FS

func Files() fs.FS { f, _ := fs.Sub(web, "web"); return f }
