// Package web embeds the four public assets served by both portals.
package web

import _ "embed"

//go:embed index.html
var Page []byte

//go:embed app.js
var Script []byte

//go:embed sw.js
var Worker []byte

//go:embed winter-fair.png
var WinterFairPNG []byte
