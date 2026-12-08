package web

import (
	"embed"
	"io/fs"
)

//go:embed static/*
var rawStatic embed.FS

// StaticFS returns the embedded static assets rooted at web/static.
func StaticFS() (fs.FS, error) {
	return fs.Sub(rawStatic, "static")
}
