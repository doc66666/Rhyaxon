// The topmost native dialog owns focus, Escape and inert background handling.
export function ask(message: string, yes = "确认继续"): Promise<boolean> {
  return new Promise(resolve => {
    const dialog = document.createElement("dialog")
    dialog.className = "decision"
    dialog.setAttribute("aria-labelledby","decisionTitle")
    dialog.setAttribute("aria-describedby","decisionBody")
    dialog.innerHTML = `<form method="dialog"><h2 id="decisionTitle">请确认操作</h2><p id="decisionBody"></p>
      <footer><button value="no" autofocus>取消</button><button class="primary" value="yes"></button></footer></form>`
    dialog.querySelector("p")!.textContent = message
    dialog.querySelector(".primary")!.textContent = yes
    dialog.onclose = () => {
      dialog.remove()
      resolve(dialog.returnValue === "yes")
    }
    document.body.append(dialog)
    dialog.showModal()
  })
}
