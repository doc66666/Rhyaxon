import MarkdownIt from "markdown-it"

export const md = new MarkdownIt({ html: false, breaks: true }).disable("image")
// A full-width colon followed immediately by text prevents CommonMark from
// closing **断点：**H2. Handle short Chinese labels without rewriting code.
md.inline.ruler.before("emphasis", "cjk_label", (state, silent) => {
  if (!state.src.startsWith("**", state.pos)) return false
  const m = /^\*\*([\p{Script=Han}][\p{L}\p{N}（） ]{0,36}：)\*\*(?=[\p{L}\p{N}])/u.exec(
    state.src.slice(state.pos, Math.min(state.posMax, state.pos + 84)),
  )
  if (!m) return false
  if (!silent) {
    state.push("strong_open", "strong", 1).markup = "**"
    state.push("text", "", 0).content = m[1]
    state.push("strong_close", "strong", -1).markup = "**"
  }
  state.pos += m[0].length
  return true
})
md.renderer.rules.link_open = (tokens, i, options, _env, renderer) => {
  tokens[i].attrSet("rel", "noreferrer noopener")
  tokens[i].attrSet("target", "_blank")
  return renderer.renderToken(tokens, i, options)
}
