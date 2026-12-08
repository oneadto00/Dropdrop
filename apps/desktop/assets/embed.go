package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:web
var embedded embed.FS

// WebFS returns the embedded local UI filesystem rooted at index.html.
func WebFS() (fs.FS, error) {
	return fs.Sub(embedded, "web")
}
