import { answerNext } from "./decision.mjs"
// Offline browser regression. A controllable OpenAI fixture holds a review
// and a worker open independently. No production profile, key or API call.
import { chromium } from "playwright-core"
import { createServer } from "node:http"
import { mkdtemp, mkdir, readFile, writeFile } from "node:fs/promises"
import { once } from "node:events"
import { execFileSync, spawn } from "node:child_process"
import { setTimeout as delay } from "node:timers/promises"
import { fileURLToPath } from "node:url"
import path from "node:path"
import assert from "node:assert/strict"

const cwd = fileURLToPath(new URL("../", import.meta.url))
const dir = path.join(cwd, ".local", "ui-lab")
await mkdir(dir, { recursive: true })
const root = await mkdtemp(path.join(dir, "node-"))
const binary = path.join(root, process.platform === "win32" ? "ui.exe" : "ui")
console.log("UI", path.basename(root))
const env = { ...process.env }
for (const k of Object.keys(env)) if (/^(RHYAX_|DEEPSEEK_API_KEY)/i.test(k)) delete env[k]
execFileSync("go", ["build", "-o", binary, "./cmd/rhyax"], {
  cwd,
  env,
  windowsHide: true,
})
const listen = async (s) => {
  s.listen(0, "127.0.0.1")
  await once(s, "listening")
  return s.address().port
}
const results = []
function check(name, ok) {
  results.push({ name, ok: !!ok })
  assert.ok(ok, name)
  console.log("OK", name)
}
let browser
async function run(width, height, fallback = false) {
  const work = path.join(root, String(width))
  const badTemp = path.join(work, "existing.txt")
  await mkdir(work)
  await writeFile(path.join(work, "existing.txt"), "ORIGINAL")
  await mkdir(path.join(work, "price"))
  await writeFile(
    path.join(work, "price", "price_test.go"),
    'package price\nimport "testing"\nfunc TestDouble(t *testing.T){if Double(3)!=6{t.Fatal("want 6")}}\n',
  )
  const checks = (name, ok) => check(width + " " + name, ok)
  const gate = Promise.withResolvers(),
    slow = Promise.withResolvers()
  let reviews = 0,
    firstWorker = false,
    secondWorker = false,
    image = false
  const errors = []
  const fixture = createServer(async (req, res) => {
    if (req.method === "GET" && req.url === "/models")
      return res.end(JSON.stringify({ data: [{ id: "local-test", context_window: 1048576 }] }))
    let raw = ""
    req.setEncoding("utf8")
    for await (const chunk of req) raw += chunk
    const data = JSON.parse(raw),
      user = JSON.stringify(
        data.messages
          .filter((message) => message.role === "user")
          .map((message) => message.content),
      )
    const msg = { role: "assistant", content: "" }
    function verifyReviewTools() {
      const names = (data.tools ?? []).map((tool) => tool.function.name)
      const inspecting = data.messages[0].content.includes("运行时已等待所有人结束本轮")
      if (
        data.stream ||
        (inspecting
          ? !names.includes("read_file") || !names.includes("run_command")
          : names.length > 0) ||
        names.some(
          (name) => !["read_file", "list_files", "search_text", "run_command"].includes(name),
        ) ||
        (data.tools ?? []).some(
          ({ function: tool }) =>
            tool.name === "run_command" &&
            (!tool.description.includes("沙箱") ||
              !tool.parameters.properties.purpose ||
              tool.parameters.properties.path),
        )
      ) {
        errors.push("unexpected review privileges: " + names.join(","))
      }
    }
    if (fallback) {
      const system = data.messages[0].content
      if (!system.includes("单个 Axon 接管")) errors.push("missing fallback prompt")
      if (system.includes("定时器唤醒")) {
        if (data.tools?.some((tool) => tool.function.name === "run_command"))
          errors.push("review can use host shell")
        if (++reviews === 1) await gate.promise
        msg.content = JSON.stringify(
          reviews === 1
            ? { action: "dispatch", step: "总结现有材料" }
            : { action: "done", summary: "材料已整理完毕" },
        )
      } else {
        msg.content = "已整理"
      }
    } else if (data.messages[0].content.includes("本项目开启 Go 自动验收")) {
      verifyReviewTools()
      msg.content = JSON.stringify(
        user.includes("TestDouble")
          ? {
              action: "done",
              summary: "价格计算已验证",
              criteria: [{ id: "R1", status: "pass", evidence: "TestDouble" }],
            }
          : { action: "dispatch", step: "在 price/price.go 实现 Double" },
      )
    } else if (data.messages[0].content.includes("定时器唤醒")) {
      verifyReviewTools()
      reviews++
      if (reviews === 1) await gate.promise
      const decision = user.includes("验证完成 V-219")
        ? { action: "done", summary: "已交付接口说明和测试 V-219" }
        : user.includes("已整理接口")
          ? {
              action: "dispatch",
              summary: "接口说明已整理",
              step: "补上空输入测试",
            }
          : { action: "dispatch", step: "整理接口文档" }
      msg.content = JSON.stringify(decision)
    } else if (data.stream) {
      if (user.includes("image_url")) image = true
      res.setHeader("content-type", "text/event-stream")
      const delta = (content) =>
        res.write("data: " + JSON.stringify({ choices: [{ delta: { content } }] }) + "\n\n")
      delta("前台")
      await delay(120)
      delta(user.includes("可以继续聊天吗") ? "验收不影响聊天" : image ? "收到了图片" : "正常回复\n\n**断点：**H2 漏记。示例 `**断点：**H2`")
      return res.end("data: [DONE]\n\n")
    } else if (user.includes("简约直达示例")) {
      if (!data.messages[0].content.includes("自主完成工作") || !data.tools?.some(t => t.function.name === "write_file"))
        errors.push("simple mode did not dispatch to worker")
      msg.content = "工作 Axon 已收到简约任务"
    } else if (data.messages.at(-1).role === "tool") {
      msg.content = "已整理接口，使用中文"
    } else if (user.includes("price/price.go")) {
      msg.tool_calls = [
        {
          id: "code",
          type: "function",
          function: {
            name: "write_file",
            arguments: JSON.stringify({
              path: "price/price.go",
              text: "package price\nfunc Double(n int)int{return 2*n}\n",
            }),
          },
        },
      ]
    } else if (user.includes("覆盖工作区根目录")) {
      msg.tool_calls = [
        {
          id: "change",
          type: "function",
          function: {
            name: "write_file",
            arguments: JSON.stringify({
              path: "existing.txt",
              text: "changed",
            }),
          },
        },
      ]
    } else if (user.includes("第 1/3 轮")) {
      firstWorker = true
      if (!user.includes("使用中文")) await slow.promise
      msg.tool_calls = [
        {
          id: "save",
          type: "function",
          function: {
            name: "write_file",
            arguments: JSON.stringify({
              path: "接口说明.md",
              text: "使用中文",
            }),
          },
        },
      ]
    } else if (user.includes("第 2/3 轮")) {
      secondWorker =
        user.includes("已整理接口") && user.includes("使用中文") && user.includes("V-219")
      msg.content = "验证完成 V-219"
    } else {
      errors.push("unexpected invocation")
      msg.content = "未完成"
    }
    res.end(JSON.stringify({ choices: [{ message: msg }] }))
  })
  let node, page
  try {
    const fixturePort = await listen(fixture)
    const free = createServer(),
      port = await listen(free)
    await new Promise((resolve) => free.close(resolve))
    const url = "http://127.0.0.1:" + port
    node = spawn(
      binary,
      ["-port", String(port), "-state", path.join(root, width + ".json"), "-workspace", work],
      {
        cwd,
        windowsHide: true,
        env: {
          ...env,
          ...(fallback ? { TEMP: badTemp, TMP: badTemp, TMPDIR: badTemp } : {}),
          RHYAX_BASE_URL: "http://127.0.0.1:" + fixturePort,
          RHYAX_MODEL: "local-test",
        },
        stdio: ["ignore", "ignore", "inherit"],
      },
    )
    for (let n = 0; n < 100; n++) {
      try {
        const s = await (await fetch(url + "/api/state")).json()
        assert.equal(s.workspace, work)
        break
      } catch (err) {
        if (err.cause?.code !== "ECONNREFUSED" || n === 99) throw err
        await delay(100)
      }
    }
    page = await browser.newPage({
      viewport: { width, height },
      reducedMotion: "reduce",
      locale: "zh-CN",
    })
    await page.addInitScript(() => {
      Object.defineProperty(navigator, "clipboard", {
        value: { writeText: async (s) => { window.copiedReply = s } },
      })
    })
    page.setDefaultTimeout(9500)
    page.on("pageerror", (e) => errors.push(e.message))
    const loc = (s) => page.locator(s)
    const click = (s) => loc(s).click()
    const openTab = async (id) => {
      if (width > 650) {
        if (id === "memory") return click('#centerNav [data-value="memory"]')
        if (id === "chat") return click('#dock [data-ui="collapse"]')
        return click('#dockTabs [data-value="' + id + '"]')
      }
      if (id === "results" || id === "memory") {
        await click('#handNav [data-value="more"]')
        return click('.handMenu [data-value="' + id + '"]')
      }
      await click('#handNav [data-value="' + id + '"]')
    }
    const text = (s, value) => loc(s).filter({ hasText: value }).last().waitFor()
    const send = async (q, strict = false) => {
      await loc("#input").fill(q)
      if (strict) {
        await click("#workMode")
        await click("#strictWork")
        await page.keyboard.press("Escape")
        checks("strict mode preserves draft", await loc("#strictWork").isChecked() && await loc("#input").inputValue() === q)
      }
      await click("#send")
      await page.waitForFunction(() => document.querySelector("#input").value === "")
    }
    const shot = (name) => page.screenshot({ path: path.join(root, width + "-" + name + ".png") })
    await page.goto(url)
    await text("#connection", "本机在线")
    await page.evaluate(async () => { await document.fonts.ready })
    await shot("home")
    checks("empty dock leaves room for the conversation", await loc("#dockBody").isHidden())
    if (width === 1366) {
      checks("four distinct workspace tabs", await loc("#dockTabs [data-value]").evaluateAll(
        buttons => buttons.map(b=>b.dataset.value).join(",") === "tasks,network,results,transfers"))
      checks("no duplicate result or transfer links", !await loc("#quickLinks :is([data-ui=results],[data-ui=transfers])").count())
      await openTab("transfers")
      checks("transfers use full workspace", await loc("#center").isHidden() &&
        await loc("#dockBody").evaluate(el => el.clientHeight > innerHeight * 0.7))
      await openTab("transfers")
      checks("repeat click restores chat", await loc("#dockBody").isHidden() && await loc("#input").isVisible())
      await click("#alerts")
      await loc("#dockBody .noticeFilters").waitFor()
      await openTab("chat")
      checks("notifications return to chat", await loc("#dockBody").isHidden() && await loc("#input").isVisible())
      const original = page.viewportSize()
      for (const w of [320, 768, 820, 1024, 1440, 2560]) {
        await page.setViewportSize({ width: w, height: 820 })
        checks("navigation fits at " + w, await page.evaluate(() =>
          ["body > header", "#dockTabs", "#compose .bar", "#scope"].every(s => {
            const element = document.querySelector(s)
            return !element.clientWidth || element.scrollWidth <= element.clientWidth + 1
          })
        ))
      }
      await page.setViewportSize(original)
      await page.emulateMedia({ reducedMotion: "reduce" })
      await loc("#motion").waitFor({ state: "hidden" })
      await page.emulateMedia({ reducedMotion: "no-preference" })
      await loc("#motion").waitFor({ state: "visible" })
    }
    checks("simple by default", (await loc("#workMode").innerText()) === "简约")
    const modeDraft = "保留原来的任务内容"
    await loc("#input").fill(modeDraft)
    await click("#workMode")
    checks("usage warning and reset", /用量可能增加.*恢复简约/.test(await loc("#workWarning").innerText()))
    checks("task options fit", await loc("#workOptions").evaluate((el) => {
      const r = el.getBoundingClientRect()
      return r.x >= 0 && r.right <= innerWidth && r.top >= 0 && el.scrollWidth <= el.clientWidth + 1
    }))
    const noInternals = async () => !/\b(?:Axons?|Manager)\b/i.test(await loc("body").innerText())
    checks("options use task language", await noInternals() && /强约束[\s\S]*允许并行处理/.test(await loc("#workOptions").innerText()))
    await shot("options")
    await click("#parallelWork")
    checks("parallel separate from strict", await loc("#parallelWork").isChecked() && !(await loc("#strictWork").isChecked()))
    checks("parallel mode preserves draft", await loc("#input").inputValue() === modeDraft)
    await click("#strictWork")
    checks("both options selected", await loc("#parallelWork").isChecked() && await loc("#strictWork").isChecked())
    await page.keyboard.press("Escape")
    checks("combined options preserve draft", await loc("#input").inputValue() === modeDraft)
    if (fallback) {
      await send("每隔1分钟持续推进紧急拆分，整理报表，最多2轮")
      const form = loc("[data-kind=timer] form").last()
      checks("one-click confirmation", !(await form.locator("input:visible").count()))
      await form.locator("button.primary").click()
      await text("#messages", "已关闭并行处理")
      checks(
        "one visible fallback warning",
        (await loc("#messages strong").filter({ hasText: "已关闭并行处理" }).count()) === 1,
      )
      await click("#work [data-act=relay]")
      await text("#panel", "命令将直接在本机运行")
      checks("fallback uses task language", await noInternals())
      await shot("fallback")
      checks(
        "fallback detail fits",
        await loc("#panel").evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
      )
      await page.keyboard.press("Escape")
      gate.resolve()
      await text("#messages", "材料已整理完毕")
      await loc("#messages [data-act=receipts]").last().click()
      await text("#panel", "命令将直接在本机运行")
      const state = await (await fetch(url + "/api/state")).json()
      checks(
        "private state omitted and persistent warning",
        !("axons" in state) && state.tasks.length === 0 && !errors.length && reviews === 2,
      )
      return
    }
    await click("#workMode")
    await click("#strictWork")
    await click("#parallelWork")
    await page.keyboard.press("Escape")
    await send("请从零自主开发一个多模块 Go 项目，简约直达示例")
    await text("#messages .md", "已收到简约任务")
    checks("no private role in chat", await noInternals())
    await loc("#messages [data-act=copy]").last().click()
    const copied = await page.evaluate(() => window.copiedReply)
    checks("copy uses public reply", copied?.includes("已收到简约任务") && !/\bAxon\b/i.test(copied))
    checks("no mandatory plan", !(await loc("[data-kind=timer]").count()) && reviews === 0)
    await click("header [data-act=settings]")
    checks("Axon defaults to unlimited", await loc("#axonLimit").inputValue() === "" && await loc("#axonLimit").getAttribute("placeholder") === "不限")
    await loc("#axonLimit").fill("1.5")
    checks("reject fractional limits", await loc("#axonLimit").evaluate((el) => !el.validity.valid))
    await loc("#axonLimit").fill("3")
    await click("#axonform .primary")
    await loc("#panel").waitFor({ state: "hidden" })
    await click("header [data-act=settings]")
    checks("Axon saved limit", await loc("#axonLimit").inputValue() === "3")
    await click("#axonform [data-act=unlimitAxon]")
    checks("Axon unlimited control", await loc("#axonLimit").inputValue() === "")
    await click("#axonform .primary")
    await loc("#panel").waitFor({ state: "hidden" })
    await click("header [data-act=settings]")
    checks("Axon unlimited restored", await loc("#axonLimit").inputValue() === "")
    checks("automatic context window", (await loc("#panel").innerText()).includes("1,048,576"))
    checks("actual input allowance", (await loc("#windowHint").innerText()).includes("1,040,384"))
    await loc("#contextTokens").fill("1048577")
    checks("provider maximum enforced", await loc("#contextTokens").evaluate((el) => !el.validity.valid))
    await loc("#contextTokens").fill("65536")
    await click("#contextform button")
    await loc("#panel").waitFor({ state: "hidden" })
    await click("header [data-act=settings]")
    checks("manual context window", (await loc("#contextTokens").inputValue()) === "65536")
    checks("manual input allowance", (await loc("#windowHint").innerText()).includes("57,344"))
    await loc("#contextTokens").fill("")
    await click("#contextform button")
    await loc("#panel").waitFor({ state: "hidden" })
    await click("header [data-act=settings]")
    checks("restore automatic context window", (await loc("#contextTokens").inputValue()) === "")
    checks("work modes only in composer",
      !await loc("#panel :is(.workRecipes,[data-id=team],[data-id=design],[data-id=verify])").count())
    await click("#panel [data-act=settingTab][data-id=timers]")
    await click("#panel [data-id=relay]")
    checks("settings template", (await loc("#input").inputValue()).includes("持续推进"))
    await send("每隔10分钟持续推进接口测试，最多3轮", true)
    const form = loc("[data-kind=timer] form").last()
    await form.waitFor()
    checks("no model call until confirmed", reviews === 0)
    checks("one-click confirmation", !(await form.locator("input:visible").count()))
    await form.locator("button.primary").click()
    await text("#work", "检查进展")
    await send("随便打个招呼")
    await text(".reply .md", "前台正常回复")
    await text(".reply .md strong", "断点：")
    await text(".reply .md code", "**断点：**H2")
    checks("foreground responsive while review held", reviews === 1 && !firstWorker)
    gate.resolve()
    await text("#work", "执行中")
    await click("#work [data-act=steer]")
    await send("使用中文")
    await text("#work", "下轮")
    checks("steering interrupted held worker", firstWorker && reviews === 2)
    await loc("#notice").waitFor({ state: "hidden" })
    checks("active tasks do not cover chat", await loc("#input").isVisible())
    await openTab("tasks")
    await loc("#miniGraph .phase").first().waitFor()
    await shot("tasks")
    await openTab("chat")
    checks("chat radius", await loc(".mine .bubble").last().evaluate(el =>
      getComputedStyle(el).borderRadius === "17px"))
    await shot("waiting")
    await click("#work [data-act=relay]")
    await text("#panel .round", "已整理接口")
    await shot("detail")
    checks(
      "dialog fits viewport",
      await loc("#panel").evaluate(
        (el) =>
          el.getBoundingClientRect().right <= innerWidth && el.scrollWidth <= el.clientWidth + 1,
      ),
    )
    await click("#panel [data-act=pause]")
    await text("#panel", "已手动暂停")
    await page.reload()
    await text("#work", "已暂停")
    await click("#work [data-act=steer]")
    await send("验收编号 V-219")
    await click("#work [data-act=resume]")
    await text("#work", "下轮")
    await click("#work [data-act=relay]")
    await click("#panel [data-act=advance]")
    await text(".reply .md", "已交付接口说明和测试 V-219")
    checks(
      "handoff, reload and final summary",
      secondWorker &&
        !(await loc("#work").isVisible()) &&
        (await loc("#messages .reply .md").filter({ hasText: "已交付接口说明" }).count()) === 1,
    )
    await page.reload()
    await click("#messages [data-act=receipts]")
    await text("#panel .round", "验证完成 V-219")
    const artifact = await loc("#panel .receiptFiles code").innerText()
    checks(
      "file log matches disk",
      /^A[0-9]+\/T[0-9]+\/接口说明\.md$/.test(artifact) &&
        (await readFile(path.join(work, artifact), "utf8")) === "使用中文",
    )
    checks("receipts kept after completion", (await loc("#panel .round").count()) === 2)
    checks("no private role in history", await noInternals())
    await shot("receipts")
    await loc("#panel [data-act=version]").last().click()
    checks("branch from first round", (await loc("#input").inputValue()).startsWith("从版本 "))
    await loc("#input").fill("")
    await openTab("memory")
    await click('.hubTabs [data-value="1"]')
    const checkpoint = loc(".hubCommit").first()
    await checkpoint.waitFor()
    const head = await checkpoint.getAttribute("data-value")
    checks("local history and parent links", !!head && await loc(".hubFocus [data-ui=hubSelect]").count() > 0 && await noInternals())
    await click("[data-ui=continueVersion]")
    checks("continue from checkpoint, keeping original history", await loc("#input").isVisible() &&
      (await loc("#input").inputValue()).startsWith("从版本 " + head.slice(0,12)))
    await loc("#input").fill("")
    await openTab("results")
    await loc('#dockBody .projectCard[title*="接口说明.md"]').first().click()
    const result=loc('#dockBody [data-ui=output]').filter({hasText:"接口说明.md"})
    await result.first().click()
    await text("#studio .paper","使用中文")
    await click("[data-preview=source]")
    checks("verified workspace output", await loc("#studio textarea").inputValue()==="使用中文")
    await click("[data-preview=close]")
    await openTab("tasks")
    checks("full-height task view", await loc("#center").isHidden() && await loc("#dockBody").isVisible())
    await openTab("chat")
    await loc("#documents").setInputFiles({
      name: "draft.html",
      mimeType: "text/html",
      buffer: Buffer.from(
        '<h1>First</h1><script>parent.invalid=true</script><img src="/must-never-load" onerror="alert(1)"/>',
      ),
    })
    await click("[data-act=docView]")
    checks(
      "static preview inert",
      (await loc(".paper h1").innerText()) === "First" &&
        (await loc(".paper :is(img,script)").count()) === 0,
    )
    await click("[data-preview=both]")
    await loc("#studio textarea").fill("<h1>Second</h1>")
    await text(".paper h1", "Second")
    const chooser=page.waitForEvent("filechooser")
    await click('[data-preview=add]')
    await (await chooser).setFiles({name:"other.ts",mimeType:"text/plain",buffer:Buffer.from("const id=42")})
    await loc('[data-preview="tab-1"]').waitFor()
    await click('[data-preview=syntax]')
    await text(".studioCode .hljs-keyword","const")
    await click('[data-preview=tree]')
    await click('[data-preview=file-0]')
    checks("draft survives tab switch",await loc("#studio textarea").inputValue()==="<h1>Second</h1>")
    checks("preview toolbar fits",await loc("#studio").evaluate(el=>el.scrollWidth<=el.clientWidth+1))
    await click('[data-preview=close]')
    await loc("dialog.decision[open]").waitFor()
    await page.keyboard.press("Escape")
    checks("dismiss keeps preview",await loc("#studio textarea").inputValue()==="<h1>Second</h1>")
    await answerNext(page)
    await click('[data-preview=close]')
    checks("draft survives preview",await loc('[data-act=docRemove]').count()===1)
    await click('[data-act=docRemove]')
    await openTab("network")
    await page.locator(".netMap").waitFor()
    await openTab("tasks")
    checks("full-height tasks after switching tabs", await loc("#center").isHidden() && await loc("#dockBody").isVisible())
    await openTab("chat")
    checks("existing reply visible immediately after leaving task map",
      await loc("#messages article").last().evaluate(el =>
        el.getClientRects().length > 0 && getComputedStyle(el).opacity === "1" && !el.getAnimations().length))
    await page.evaluate(() => {
      const canvas = document.createElement("canvas")
      canvas.width = 120
      canvas.height = 80
      canvas.getContext("2d").fillRect(10, 10, 10, 10)
      return new Promise((resolve) =>
        canvas.toBlob((blob) => {
          const dt = new DataTransfer()
          dt.items.add(new File([blob], "sample.png", { type: "image/png" }))
          document.dispatchEvent(
            new ClipboardEvent("paste", {
              clipboardData: dt,
              bubbles: true,
              cancelable: true,
            }),
          )
          resolve()
        }),
      )
    })
    await loc("#images img").waitFor()
    await click("#send")
    await text(".reply .md", "收到了图片")
    checks("image pasted and sent", image && (await loc(".mine img").count()) === 1)
    await send("后台处理，覆盖工作区根目录 existing.txt")
    for(let attempt=0;attempt<95;attempt++){
      if((await readFile(badTemp,"utf8").catch(()=>""))==="changed")break
      await delay(100)
    }
    checks("automatic local overwrite", (await readFile(badTemp,"utf8"))==="changed" &&
      !(await loc("#approvals [data-act=approval]").count()))
    const {readdir}=await import("node:fs/promises")
    const backups=await readdir(path.join(work,".rhyax-history"),{recursive:true})
    const previous=backups.find(f=>path.basename(f)==="existing.txt")
    checks("overwrite preserves backup",!!previous && await readFile(path.join(work,".rhyax-history",previous),"utf8")==="ORIGINAL")
    await send("每隔10分钟持续推进另一个目标")
    await loc("[data-kind=timer] [data-act=no]").last().click()
    await loc("[data-kind=timer]").waitFor({ state: "hidden" })
    checks(
      "decline creates no schedule",
      !(await (await fetch(url + "/api/state")).json()).timers?.length,
    )
    await send("每隔1分钟持续推进 请从零自主开发一个多模块 Go 项目，实现本地数据处理库。", true)
    checks("strict selection is one-shot", (await loc("#workMode").innerText()) === "简约")
    await text("#messages .md", "先确定接口和测试用例")
    await loc("[data-kind=timer] form").last().waitFor()
    checks(
      "project authorization before design",
      !(await (await fetch(url + "/api/state")).json()).timers?.length,
    )
    await loc("[data-kind=timer] [data-act=no]").last().click()
    await loc("[data-kind=timer]").waitFor({ state: "hidden" })
    await send("每隔1分钟持续推进 Go 自动验收[price]，实现价格翻倍，最多2轮", true)
    const verifyCard = loc("[data-kind=timer] form").last()
    checks("one-click verification confirmation", !(await verifyCard.locator("input:visible").count()))
    await verifyCard.locator("button.primary").click()
    await text("#work", "编译与测试")
    await send("可以继续聊天吗？")
    await text(".reply .md", "验收不影响聊天")
    checks("chat while testing", await loc("#work").isVisible())
    await loc(".reply .md").filter({ hasText: "价格计算已验证" }).waitFor({ timeout: 145000 })
    await loc("#messages [data-act=receipts]").last().click()
    await click("#panel .verification[data-ok=true] summary")
    checks("baseline retained", (await loc("#panel .verification[data-ok=false]").count()) === 1)
    await text("#panel .verification pre", "PASS: TestDouble")
    checks(
      "actual compiler and test logs",
      (await loc("#panel .verification[data-ok=true]").count()) === 1,
    )
    checks(
      "requirement and test evidence",
      (await loc("#panel .verification li").innerText()).includes("实现价格翻倍"),
    )
    checks(
      "verification fits",
      await loc("#panel").evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
    )
    await shot("verification")
    // Exercise historical diagnostics after a reload. Only the browser's
    // response is changed, never the project's on-disk verification state.
    await page.route("**/api/state", async (route) => {
      const response = await route.fetch()
      const snapshot = await response.json()
      const delivery = snapshot.messages.findLast((m) => m.rounds?.length)
      const last = delivery.rounds.at(-1)
      const issue = { key: "module/price", first: 1, hits: 1, owner: last.worker }
      const mod = { module: "price", owner: last.worker, checkedRound: 1 }
      delivery.rounds = [
        { ...last, moduleChecks: [{ ...mod, status: "fail", detail: "<b>expected 42</b>" }],
          findings: [{ ...issue, state: "new" }] },
        { ...last, moduleChecks: [{ ...mod, status: "pass", checkedRound: 2 },
            { module: "base", owner: "A10", checkedRound: 1, status: "pass" }],
          findings: [{ ...issue, state: "resolved" }],
          criteria: last.criteria.map((c) => ({ ...c, verifiedBy: ["TestDouble"] })) },
      ]
      await route.fulfill({ response, json: snapshot })
    })
    await page.reload()
    await loc("#messages [data-act=receipts]").last().click()
    const recent = loc("#panel .round").first()
    const prior = loc("#panel .round").last()
    for (const title of ["本轮实测", "模块自测", "跨轮诊断"])
      await recent.locator("summary").filter({ hasText: title }).first().click()
    await prior.locator("summary").filter({ hasText: "模块自测" }).click()
    const info = await recent.innerText()
    checks("execution and cache distinguished", info.includes("本轮执行") && info.includes("复用第 1 轮"))
    checks("resolved issue with test evidence", info.includes("已解决 · module/price") && info.includes("实测依据 · TestDouble"))
    checks("escaped historical compiler output", (await prior.innerText()).includes("<b>expected 42</b>"))
    checks("diagnostics fit", await loc("#panel").evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
    checks(
      "no rendering errors",
      !errors.length && (await page.evaluate(() => document.body.scrollWidth <= innerWidth)),
    )
  } catch (e) {
    if (page) {
      await page.screenshot({ path: path.join(root, width + "-failure.png") }).catch(() => {})
    }
    console.error(errors)
    throw e
  } finally {
    gate.resolve()
    slow.resolve()
    await page?.close()
    if (node?.exitCode === null) {
      const exited = once(node, "exit")
      node.kill()
      await exited
    }
    fixture.closeAllConnections()
    fixture.close()
  }
}
try {
  browser = await chromium.launch({
    headless: true,
    ...(process.env.RHYAX_BROWSER
      ? { executablePath: process.env.RHYAX_BROWSER }
      : { channel: "chrome" }),
  })
  await run(375, 812, true)
  for (const v of [
    [1366, 850],
    [390, 844],
    [340, 700],
  ])
    await run(...v)
} finally {
  await browser?.close()
  await writeFile(path.join(root, "checks.json"), JSON.stringify(results, null, 2))
}
