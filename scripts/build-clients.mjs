// Run via npm run build:clients [-- windows-amd64 linux-amd64 linux-arm64].
import { spawnSync } from "node:child_process"
import { mkdirSync } from "node:fs"

const supported = ["windows-amd64", "linux-amd64", "linux-arm64"]
const targets = process.argv.length > 2 ? process.argv.slice(2) : supported
for (const id of targets) {
  if (!supported.includes(id)) throw Error("不支持的构建目标 " + id)
}
for (const id of new Set(targets)) {
  const [GOOS, GOARCH] = id.split("-")
  const out = ".local/clients/" + id
  mkdirSync(out, {recursive:true})
  const file = out + "/rhyaxon" + (GOOS === "windows" ? ".exe" : "")
  const result = spawnSync("go", ["build", "-trimpath", "-tags", "mesh,client", "-o", file, "./cmd/rhyax"], {
    stdio: "inherit",
    env: {...process.env, GOOS, GOARCH, CGO_ENABLED:"0"},
  })
  if (result.error) throw result.error
  if (result.status !== 0) process.exit(result.status ?? 1)
  console.log("✓ " + file)
}
