package ui

import (
	"embed"
	"io/fs"
)

//go:embed static/*
var rawFS embed.FS

func FS() fs.FS {
	sub, err := fs.Sub(rawFS, "static")
	if err != nil {
		return rawFS
	}
	return sub
}
