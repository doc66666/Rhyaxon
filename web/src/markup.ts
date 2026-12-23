import MarkdownIt from "markdown-it"

export const md = new MarkdownIt({ html: false, breaks: true }).disable("image")
md.renderer.rules.link_open = (tokens, i, options, _env, renderer) => {
  tokens[i].attrSet("rel", "noreferrer noopener")
  tokens[i].attrSet("target", "_blank")
  return renderer.renderToken(tokens, i, options)
}
