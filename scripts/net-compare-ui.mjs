// Check both offline viewers against the published tables without network access.
import assert from "node:assert/strict"
import { readFile } from "node:fs/promises"
import { resolve, join } from "node:path"
import { pathToFileURL } from "node:url"
import { chromium } from "playwright-core"

const dir = resolve(process.argv[2] || "docs/experiments/1227")
const browser = await chromium.launch({channel: "chrome", headless: true})
try {
  const page = await browser.newPage({viewport: {width: 1220, height: 890}})
  const errors = []
  page.on("pageerror", err => errors.push(err.message))
  await page.goto(pathToFileURL(join(dir, "routes.html")).href)
  if (process.argv.includes("--capture")) {
    await page.screenshot({path: join(dir, "routes.png"), fullPage: true})
  }
  for (const width of [1220, 390]) {
    await page.setViewportSize({width, height: 860})
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true)
  }
  const results = await page.evaluate(() => {
    let checked = 0, warnings = 0
    for (const id of Object.keys(records)) {
      run.value = id
      for (let i = 0; i < 5; i++) {
        phase = i
        for (let k = 0; k < 12; k++) {
          block.value = String(k)
          draw()
          const cards = document.querySelectorAll("article")
          if (cards.length !== records[id].rows.length / 60 || /undefined|NaN/.test(document.body.textContent)) {
            throw Error("incomplete route view " + id)
          }
          checked += cards.length
          warnings += document.querySelectorAll("article .warn").length
        }
      }
    }
    return {checked, warnings}
  })
  const blocks = (await readFile(join(dir, "blocks.csv"), "utf8")).trim().split("\n")
  const index = blocks.shift().split(",").indexOf("retries")
  assert.equal(results.checked, blocks.length)
  assert.equal(results.warnings, blocks.filter(row => +row.split(",")[index] > 0).length)
  await page.setViewportSize({width: 1280, height: 840})
  await page.goto(pathToFileURL(join(dir, "playback.html")).href)
  for (let i = 0; i < 4; i++) {
    await page.selectOption("#run", String(i))
    await page.selectOption("#viewer", "6")
    for (const control of ["#down", "#end"]) {
      await page.click(control)
      assert.equal(await page.textContent("#agree"), "24 / 24")
    }
  }
  if (process.argv.includes("--capture")) {
    await page.selectOption("#run", "0")
    await page.selectOption("#viewer", "3")
    await page.click("#down")
    await page.screenshot({path: join(dir, "recovery.png"), fullPage: true})
  }
  assert.deepEqual(errors, [])
  console.log({...results, topologyViews: 8})
} finally {
  await browser.close()
}
