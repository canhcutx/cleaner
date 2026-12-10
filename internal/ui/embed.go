package ui

import (
	"embed"
	"io/fs"
)

//go:embed all:assets
var rawAssets embed.FS

// Assets exposes Mole Desktop's embedded offline SPA rooted at assets/.
var Assets fs.FS = mustSubAssets()

func mustSubAssets() fs.FS {
	sub, err := fs.Sub(rawAssets, "assets")
	if err != nil {
		panic(err)
	}
	return sub
}
