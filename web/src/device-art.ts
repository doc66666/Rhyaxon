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

export function machineArt(os = "", role = "") {
  const index = /android|ios/i.test(os) ? 3
    : /服务器|server|nas\b/i.test(role) ? 2
    : /笔记本|laptop|notebook/i.test(role) ? 1
    : os ? 0 : 4
  return `<svg viewBox="0 0 160 156" class="netRig" aria-hidden="true" stroke-linejoin="round" stroke-linecap="round" stroke="#6b717d" stroke-width=".95">
    <path class="plinth" d="M1 111 79 72 158 111 80 150Z"/>
    <path d="M1 116 80 155 158 116" stroke="#363d47" fill="none"/>
    <use href="#map-device-${index}"/>
  </svg>`
}
