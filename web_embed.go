package knowledgehub

import (
	"embed"
	"io/fs"
)

//go:embed all:web/dist
var embeddedWeb embed.FS

// WebDistFS returns the embedded frontend build directory (web/dist).
func WebDistFS() (fs.FS, error) {
	return fs.Sub(embeddedWeb, "web/dist")
}
