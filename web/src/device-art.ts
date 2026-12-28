// Device illustrations from docs/prototypes/rhyaxon-client-studio.html.
// Use one set of SVG symbols for the map, including a neutral glyph for peers
// that have not shared a device profile.
const seq = (n: number, f: (i: number) => string) => Array.from({ length: n }, (_, i) => f(i)).join("")
const G = (key: string) => "url(#map-metal-" + key + ")"
const optic=(n=14,w=91)=>seq(n,j=>`<path d="M0 ${24+j*.98} C${w*.33} ${42-j*1.5} ${w*.5} ${-7+j*2.7} ${w} ${15+j*1.12}" stroke="${j%3===1?'#c0cfe3':'var(--wave)'}" stroke-width=".58" fill="none" opacity="${.53+j*.022}"/>`)
const face = (x: number, y: number, w: number, h: number, lean: number) =>`<g transform="matrix(1 ${lean} 0 1 ${x} ${y})">
 <rect x="0" width="${w}" height="${h}" rx="3" fill="${G('b')}" stroke="#a1a5ab"/>
 <rect x="3" y="3" width="${w-6}" height="${h-7}" rx="1" fill="#0b1018" stroke="#464f60" stroke-width=".7"/>
 <g transform="translate(3 ${(h-47)/2})">${optic(15,w-6)}</g>
 <circle cx="${w-6}" cy="${h-1.9}" r=".68" fill="#c6d4ea" stroke="none"/></g>`
const machines = [
 `<path d="M42 101 62 91 89 104 68 115 42 103Z" fill="${G('f')}"/>
 <path d="M57 80 67 85V106L57 101Z" fill="#79818c"/><path d="M67 85 72 82V103L67 106Z" fill="#373e48"/>
 <g transform="translate(4 -2)">
 <path d="M85 50 115 35 137 46 107 61Z" fill="${G('f')}"/>
 <path d="M85 50 107 61V112L85 101Z" fill="#3b424d"/>
 <path d="M107 61 137 46V97L107 112Z" fill="${G('b')}"/>
 <g transform="matrix(1 -.5 0 1 111 65)">${seq(7,j=>`<path d="M0 ${j*3}h22" stroke="#59616e" stroke-width=".8"/>`)}<circle cx="17" cy="35" r="1.55" fill="var(--signal)"/></g></g>
 <path d="M14 12 20 9 113 54 113 112 107 115Z" fill="#575e69" stroke="#949ca9"/>
 ${face(14,12,94,59,.48)}
 <path d="M18 99 30 93 73 114 61 121Z" fill="#272d35"/><path d="m24 99 37 18m-34-20 37 18" stroke="#747f91" stroke-width="1.5"/>`,
 `<path d="M42 13 47 11 136 55 134 109 131 111Z" fill="#535862"/>
 ${face(42,13,90,54,.49)}
 <path d="M42 67 132 111 92 132 3 88V84Z" fill="#333943"/>
 <path d="M42 66 132 110 93 128 3 84Z" fill="${G('f')}"/>
 <g transform="matrix(1 .49 -1 .49 44 70)">${seq(4,j=>seq(13,k=>`<rect x="${k*6}" y="${j*5}" width="5" height="4" rx=".8" fill="#1a1f27" stroke="none"/>`))}<rect x="29" y="23" width="22" height="9" rx="1.3" stroke="#282f39" fill="none"/></g>`,
 seq(3,j=>`<g transform="translate(0 ${43-21*j})">
 <path d="M21 43 75 16 136 46 81 74Z" fill="${G('f')}"/>
 <path d="M21 43 81 74V92L21 61Z" fill="${G('b')}"/>
 <path d="M81 74 136 46V64L81 92Z" fill="#20252d"/>
 <g transform="matrix(1 .51 0 1 25 50)">
 <rect x="0" width="52" height="10" rx="2" fill="#101319" stroke="#545b67"/>
 <circle cx="5" cy="5" r="1.25" fill="#a0c6cc" stroke="none"/>
 ${seq(12,k=>`<path d="M${16+k*2.85} 2.6v5" stroke="#505663"/>`)}</g>
 <g transform="matrix(1 -.51 0 1 87 75)">${seq(3,k=>`<path d="M0 ${k*3}h42" stroke="#434b57"/>`)}</g></g>`),
 `<g transform="matrix(.79 .395 -.88 .44 104 72)"><rect x="4" y="4" width="55" height="96" rx="9" stroke="#77808a" fill="${G('f')}"/><rect x="0" y="0" width="55" height="96" rx="9" stroke="#969fa9" fill="#222932"/>
 <rect x="3" y="3" width="49" height="90" rx="8" fill="#080c11" stroke="#464d55"/><path d="M22 7h11m-14 81h17" stroke="#7e8794" stroke-width="2"/><g transform="translate(3 17) scale(1 1.2)">${optic(11,49)}</g></g>`,
 `<path d="M21 76 74 49 126 75 74 102Z" fill="${G("f")}"/>
  <path d="M21 76 74 102 126 75V89L74 116 21 90Z" fill="${G("b")}"/>
  <path d="M74 102V116M31 86l13 6" stroke="#8594a8"/>
  <g fill="none" stroke="#a8b4c6" transform="translate(74 76) scale(1 .5)">
    <circle r="6"/><circle r="14"/><circle r="22" stroke-dasharray="42 6"/>
  </g>`,
]

export const deviceSymbols = `<svg class="netSymbols" width="0" height="0" aria-hidden="true"><defs>
  <linearGradient id="map-metal-f" x2="1" y2="1"><stop stop-color="#676d77"/><stop offset="1" stop-color="#323742"/></linearGradient>
  <linearGradient id="map-metal-b" x2="1" y2="1"><stop stop-color="#282e39"/><stop offset="1" stop-color="#101317"/></linearGradient>
  ${machines.map((machine,i)=>`<g id="map-device-${i}" transform="translate(${i===1?16:7} ${i===1?9:i===0?8:2}) scale(.93)">${machine}</g>`).join("")}
</defs></svg>`

// One symbol per subnet, independent of the private devices behind it.
const solids = [
  `<path fill="#151b24" d="M80 17 126 64 80 117 34 64Z"/>
   <path d="M80 17 64 81 80 117 96 81 80 17M34 64l30 17h32l30-17M34 64h92M53 44l18 9h18l18-9M64 81l32-17M96 81 64 64"/>`,
  `<path fill="#121923" d="M80 18 124 39V90L80 113 36 90V39Z"/>
   <path d="M36 39 80 61 124 39M80 61v52M36 56l44 22 44-22M36 73l44 22 44-22M50 32l44 22v51M65 25l44 22v51M51 98V47l44-22M66 105V54l44-22"/>`,
  `<path fill="#121923" d="M80 13 129 91 80 115 31 91Z"/>
   <path d="M80 13v102M31 91l49-20 49 20M43 72l37 19 37-19M56 51l24 14 24-14M69 31l11 7 11-7M80 13 55 103M80 13l25 90"/>`,
  `<path fill="#131c27" d="M36 43v47a44 22 0 0 0 88 0V43"/>
   ${seq(4,i=>`<ellipse cx="80" cy="${42+i*16}" rx="44" ry="22" fill="${i===0 ? "#161f2c" : "none"}"/>`)}
   <ellipse cx="80" cy="42" rx="21" ry="10"/><path d="M56 61v47M80 64v48M104 61v47"/>`,
]
export function subnetArt(key?: string) {
  const hash = Array.from(key ?? "").reduce((a, c) => (Math.imul(a, 31) + c.charCodeAt(0)) >>> 0, 0)
  const shape = solids[(hash ^ (hash >>> 11)) & 3]
  return `<svg viewBox="0 0 160 156" class="netRig netGlobe" aria-hidden="true" fill="none" stroke-linejoin="round" stroke-linecap="round">
    <ellipse cx="80" cy="113" rx="73" ry="34" stroke="#37404c" stroke-dasharray="3 6"/>
    <path d="M19 110v6a61 27 0 0 0 122 0v-6" fill="#151921" stroke="#4b5462"/>
    <ellipse cx="80" cy="110" rx="61" ry="27" fill="#151920" stroke="#6e7e95"/>
    <ellipse cx="80" cy="110" rx="48" ry="20" stroke="#404e62"/>
    <g stroke="${key ? "#9cacc1" : "#bacfe9"}" stroke-width="1.45">
      ${key ? shape : `<circle cx="80" cy="67" r="45" fill="#111720"/>
      <g transform="rotate(-25 80 67)">
        <ellipse cx="80" cy="67" rx="23" ry="45"/>
        <path d="M80 22v90M35 67h90M42 43q38 13 76 0M42 91q38-13 76 0" opacity=".65"/>
      </g>
      <path d="M120 47c44-4-61 72-88 50q-5-6 6-18" stroke-width="2.7"/>
      <circle cx="103" cy="76" r="4.5" fill="#d7e6f9" stroke="#1b2331"/>`}
    </g>
  </svg>`
}

export function deviceGlyph(os = "", role = "") {
  return /android|ios/i.test(os) || /手机|平板/.test(role) ? "phone"
    : /服务器|server|nas\b|归档|集群/i.test(role) ? "rack"
    : /笔记本|laptop|notebook|便携/i.test(role) ? "notebook"
    : os ? "pc" : "nodes"
}

export function machineArt(os = "", role = "") {
  const index = ["pc","notebook","rack","phone","nodes"].indexOf(deviceGlyph(os, role))
  return `<svg viewBox="0 0 160 156" class="netRig" aria-hidden="true" stroke-linejoin="round" stroke-linecap="round" stroke="#6b717d" stroke-width=".95">
    <path class="plinth" d="M1 111 79 72 158 111 80 150Z"/>
    <path d="M1 116 80 155 158 116" stroke="#363d47" fill="none"/>
    <use href="#map-device-${index}"/>
  </svg>`
}
