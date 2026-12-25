//go:build client

// Package clientassets contains only the files served by the local workbench.
package clientassets

import "embed"

const Bundled = true

//go:embed web/index.html web/dist/app.js web/shell.css web/station.css web/style.css web/enroll.html web/enroll.js assets/beacons.svg
var Files embed.FS
