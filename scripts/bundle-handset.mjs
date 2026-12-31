import { build } from "esbuild"
import { fileURLToPath } from "node:url"
import { resolve } from "node:path"
await build({
  entryPoints:[process.argv[3] || fileURLToPath(new URL("../web/src/handset.ts",import.meta.url))],
  bundle:true, minify:true, loader:{".svg":"text"}, target:"chrome110", platform:"browser",
  outfile:resolve(process.argv[2],"handset.js"),
})
