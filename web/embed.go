// Package web holds the dashboard. Its production build in dist/ is committed
// and embedded so freelaned is one binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built dashboard.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is a valid constant path, so this cannot happen
	}
	return sub
}
