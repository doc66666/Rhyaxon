// Exercise the production map projection, without a browser or a simulated client.
import assert from 'node:assert/strict'
import { build } from 'esbuild'

const bundle = await build({
  stdin: { contents: 'export {expandMap} from "./web/src/topology"; export {peerState} from "./web/src/station"', resolveDir: process.cwd() },
  bundle: true, write: false, format: 'esm', loader: { '.svg': 'text' }
})
// Only the view modules' import-time DOM hooks need a browser shim.
globalThis.HTMLElement = class {}
globalThis.customElements = { define() {}, get() {} }
globalThis.document = { addEventListener() {} }
globalThis.window = globalThis.document
globalThis.MutationObserver = class { observe() {} }
globalThis.IntersectionObserver = class {}
globalThis.matchMedia = () => ({ matches: false, addEventListener() {} })
const { expandMap, peerState } = await import('data:text/javascript;base64,' + Buffer.from(bundle.outputFiles[0].contents).toString('base64'))
const row = (id, to, route, age = 0) => ({ id, name: id, links: to ? [{ to, route }] : [], age })
const root = row('a')
const paired = state => [{ key: 'b', name: 'b', members: [{ mapId: 'b' }], state }]
const link = row('b', 'c', 'direct', 100)
const stale = row('c', 'b', 'available')
const tail = row('c', 'd', 'relay')
for (const reports of [[link, stale], [stale, link], [link, { ...stale, age: 100 }]]) {
  const entries = paired('connected')
  assert.equal(expandMap(entries, [root, ...reports, tail, row('d')]).length, 0)
  for (const name of ['c', 'd']) assert.equal(entries.find(e => e.name === name)?.state, 'unknown')
}
const entries = paired('available')
assert.equal(expandMap(entries, [root, link, tail, row('d')]).length, 0)
assert.equal(entries.length, 3)
const live = paired('connected')
assert.deepEqual(expandMap(live, [root, link, tail, row('d')]).map(e => e.route), ['direct', 'relay'])
assert.equal(live.find(e => e.name === 'd').via, 'via-c')
for (const route of ['direct', 'relay']) {
  assert.match(peerState({ online: true, route, connected: false }), /待验证/)
  assert.doesNotMatch(peerState({ online: true, route, connected: true }), /待验证/)
}
console.log('PASS map evidence, replay order, disconnected roster, indirect paths, route labels')
