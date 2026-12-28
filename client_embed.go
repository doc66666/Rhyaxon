//go:build client

// Package clientassets contains only the files served by the local workbench.
package clientassets

import "embed"

const Bundled = true

//go:embed web/index.html web/dist/app.js web/dist/mobile.js web/shell.css web/station.css web/style.css web/setup.html web/setup.css web/dist/setup.js web/enroll.html web/dist/enroll.js assets/beacons.svg assets/jetbrains-mono.woff2 assets/jetbrains-mono-OFL.txt assets/noto-sans-sc.woff2 assets/noto-sans-sc-OFL.txt
var Files embed.FS
