// Render the actual mark at each Windows shell size, including 125% and 150%.
import { readFile, writeFile } from "node:fs/promises"
import { join } from "node:path"
import { chromium } from "playwright-core"

const output = process.argv[2]
const svg = await readFile(new URL("../assets/rhyaxon.svg", import.meta.url), "utf8")
const sizes = [16, 20, 24, 28, 32, 36, 40, 48, 60, 64, 72, 80, 96, 128, 256]
const browser = await chromium.launch({ channel: "chrome", headless: true })
try {
  const page = await browser.newPage({ viewport: { width: 884, height: 160 } })
  await page.setContent('<style>body{margin:0}svg{display:block;color:white}</style>' + svg)
  await page.screenshot({ path: join(output, "signature.png"), omitBackground: true })
  await page.evaluate(() => {
    const svg = document.querySelector("svg")
    const mark = svg.querySelector(".rx-symbol")
    mark.removeAttribute("transform")
    mark.setAttribute("stroke", "currentColor")
    mark.setAttribute("stroke-linejoin", "round")
    svg.replaceChildren(mark)
    svg.setAttribute("viewBox", "-33 -73 387 387")
    svg.style.cssText = "background:black;border-radius:23%;color:white"
  })

  const directory = Buffer.alloc(6 + 16 * sizes.length)
  directory.writeUInt16LE(1, 2)
  directory.writeUInt16LE(sizes.length, 4)
  const frames = [directory]
  let offset = directory.length
  for (const [index, size] of sizes.entries()) {
    await page.setViewportSize({ width: size, height: size })
    await page.evaluate(size => {
      const svg = document.querySelector("svg")
      svg.setAttribute("width", size)
      svg.setAttribute("height", size)
      // The fine calligraphic strokes would disappear below a pixel in the tray.
      svg.setAttribute("stroke-width", Math.max(2, 410 / size - 7))
    }, size)
    const png = await page.screenshot({ omitBackground: true })
    const entry = 6 + index * 16
    directory[entry] = directory[entry + 1] = size % 256
    directory.writeUInt16LE(1, entry + 4)
    directory.writeUInt16LE(32, entry + 6)
    directory.writeUInt32LE(png.length, entry + 8)
    directory.writeUInt32LE(offset, entry + 12)
    frames.push(png)
    offset += png.length
  }
  await writeFile(join(output, "brand.ico"), Buffer.concat(frames))
} finally {
  await browser.close()
}
