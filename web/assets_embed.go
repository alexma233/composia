//go:build webui

package web

import (
	"embed"
	"io/fs"
)

//go:embed all:build
var build embed.FS

var Assets, _ = fs.Sub(build, "build")
