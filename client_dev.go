//go:build !client

// Package clientassets reads the workbench from the checkout during development.
package clientassets

import "os"

const Bundled = false

var Files = os.DirFS(".")
