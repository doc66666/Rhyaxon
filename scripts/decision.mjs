// Arm before the click, including prompts opened after a network response.
export async function answerNext(page, accept = true) {
  await page.evaluate(yes => {
    const watcher = new MutationObserver(() => {
      const button = document.querySelector('dialog.decision[open] button[value="'+(yes?"yes":"no")+'"]')
      if (!button) return
      watcher.disconnect()
      button.click()
    })
    watcher.observe(document.body, {childList:true, subtree:true, attributes:true,attributeFilter:["open"]})
  }, accept)
}
