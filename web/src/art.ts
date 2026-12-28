import source from "../../assets/beacons.svg"

// Static optical weight for message-sized marks. Only the header moves.
export const beacons = source
  .replace('role="img"', 'aria-hidden="true"')
  .replace(/<title>.*?<\/title>/, "")

const strokes: Record<string, string> = {
  swarm: "M12 8l3.5 2v4L12 16l-3.5-2v-4zM12 8V3m0 0L9 5m3-2 3 2M8.5 14 4 17m0 0 3 .8M4 17l.5-3M15.5 14l4.5 3m0 0-3 .8m3-.8-.5-3M4 10l2-3m12 0 2 3M10 20h4",
  interlink: "M9 5H7a5 5 0 0 0 0 10h3m4-6h3a5 5 0 1 1 0 10h-2M7 12h10M12 4v3m0 10v3",
  search: "M18 10a7.5 7.5 0 1 1-15 0 7.5 7.5 0 0 1 15 0ZM16 16l5 5",
  rack: "M3 3h18v7H3zM3 14h18v7H3zM6 6.5h1M6 17.5h1M13 6.5h5M13 17.5h5",
  notebook: "M4 16V5h16v11M2 16h20l-2 3H4z",
  thermometer: "M9 13V5a3 3 0 0 1 6 0v8a5 5 0 1 1-6 0ZM12 10v8m6-12h3m-3 4h2",
  gpu: "M2 5h20v13H2zM6 18v2h9v-2M10 11.5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0Zm9 0a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0Z",
  plug: "M5 8h14v3a7 7 0 0 1-14 0zM9 3v5m6-5v5m-3 10v4",
  windows: "M3 7h14v13H3zM7 4h14v13M3 11h14",
  plus: "M5 12h14M12 5v14",
  minus: "M5 12h14",
  target: "M12 2v4m0 12v4M2 12h4m12 0h4M20 12a8 8 0 1 1-16 0 8 8 0 0 1 16 0ZM14 12a2 2 0 1 1-4 0 2 2 0 1 1 4 0Z",
  restore: "M4 9V4m0 5h5M5 8a8 8 0 1 1-.5 7",
  transfer: "M7 3v16m-4-4 4 4 4-4m6 6V5m-4 4 4-4 4 4",
  bookmark:"M6 4q0-1 1-1h10q1 0 1 1v17l-6-4-6 4z",
  chat: "M5 4h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-8l-5 3v-3H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2ZM8 9h8M8 13h5",
  more: "M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h6v6h-6z",
  menu: "M3 5h18M3 12h18M3 19h18",
  side: "M4 4h16q1 0 1 1v14q0 1-1 1H4q-1 0-1-1V5q0-1 1-1M15 4v16",
  bell: "M4 17h16c-1.3-2-2-3.4-2-8a6 6 0 1 0-12 0c0 4.6-.7 6-2 8ZM10 20q2 2.6 4 0",
  sync: "M3 8h17l-4-4M21 16H4l4 4",
  web: "M3 4h18v16H3zM3 9h18M6 6.5h.5M9 6.5h.5",
  file: "M5 3h9l5 5v13H5zM14 3v6h5M9 13h6M9 17h4",
  view: "M3 4h18v16H3zM12 4v16",
  graph: "M3 4h6v6H3zM15 14h6v6h-6zM9 7h5q4 0 4 4v3M6 10v3q0 4 4 4h5",
  nodes: "M12 2a3 3 0 1 0 .01 0ZM5 15a3 3 0 1 0 .01 0ZM19 15a3 3 0 1 0 .01 0ZM10 8l-4 7M14 8l4 7M8 18h8",
  eye: "M2 12Q12-3 22 12 12 27 2 12ZM15.3 12a3.3 3.3 0 1 0-6.6 0 3.3 3.3 0 1 0 6.6 0Z",
  movie: "M3 6h12v12H3zM15 10l6-3v10l-6-3",
  people: "M16 20v-1a5 5 0 0 0-5-5H7a5 5 0 0 0-5 5v1M9 3a4 4 0 1 0 .01 0M16 3a4 4 0 0 1 0 8M18 14q4 1 4 6",
  right: "m9 6 6 6-6 6",
  code: "m7 7-5 5 5 5m10-10 5 5-5 5M14 4l-4 16",
  expand: "M3 9V3h6M15 3h6v6M21 15v6h-6M9 21H3v-6",
  small: "M9 3v6H3M15 3v6h6M21 15h-6v6M3 15h6v6",
  lock: "M6 10h12q2 0 2 2v7q0 2-2 2H6q-2 0-2-2v-7q0-2 2-2ZM7 10V7a5 5 0 0 1 10 0v3M12 14v3",
  pc: "M4 3.5h16q1.5 0 1.5 1.5v11q0 1.5-1.5 1.5H4q-1.5 0-1.5-1.5V5q0-1.5 1.5-1.5ZM12 18v3M8 21h8",
  phone: "M7 2h10q1 0 1 1v18q0 1-1 1H7q-1 0-1-1V3q0-1 1-1ZM11 19h2",
  fetch: "M12 3v12m-5-5 5 5 5-5M4 16v5h16v-5",
  back: "M20 12H4m6-6-6 6 6 6",
  attach:
    "M20 11l-8.7 8.7a5.3 5.3 0 0 1-7.5-7.5l9.4-9.4a3.7 3.7 0 1 1 5.25 5.25l-9.3 9.3a2.1 2.1 0 0 1-3-3L14.7 5.8",
  tide: "M2 9q2.5-3 5 0t5 0 5 0 5 0M2 15q2.5-3 5 0t5 0 5 0 5 0",
  copy: "M10 8h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2h-8a2 2 0 0 1-2-2v-9a2 2 0 0 1 2-2Zm-6 7V5a2 2 0 0 1 2-2h8",
  settings:
    "M4 7h5m4 0h7M4 17h8m4 0h4M13 7a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0ZM17 17a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0Z",
  picture:
    "M6 3.75h12A2.25 2.25 0 0 1 20.25 6v12A2.25 2.25 0 0 1 18 20.25H6A2.25 2.25 0 0 1 3.75 18V6A2.25 2.25 0 0 1 6 3.75ZM3.8 16.8l4.1-4.1a1.5 1.5 0 0 1 2.2 0l3 3 1.9-1.9a1.5 1.5 0 0 1 2.1 0l3.1 3.1M16.4 9a1.45 1.45 0 1 1-2.9 0 1.45 1.45 0 1 1 2.9 0Z",
  send: "M12 20V4m-7 7 7-7 7 7",
  close: "M6 6l12 12M6 18 18 6",
  folder:
    "M3 7V5.8A1.8 1.8 0 0 1 4.8 4H9l2.5 3h7.7A1.8 1.8 0 0 1 21 8.8v8.9a1.8 1.8 0 0 1-1.8 1.8H4.8A1.8 1.8 0 0 1 3 17.7V7Zm0 3h18",
  clock: "M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM12 7v5l3 2",
  pool: "m12 3 9 4.7-9 4.7-9-4.7L12 3ZM3 12l9 4.7 9-4.7M3 16.3 12 21l9-4.7",
  pref: "M3 8c4.5-5.2 8 5.2 12.5 0M3 15.5c4.5-5.2 8 5.2 12.5 0M19 4v6m-3-3h6",
  pulse: "M2 12h4l3-8 5.2 16 3-8H22",
  play: "M7 5.5a.9.9 0 0 1 1.4-.8l10.4 6.5a.9.9 0 0 1 0 1.6L8.4 19.3a.9.9 0 0 1-1.4-.8Z",
  pause: "M8 5v14M16 5v14",
  stop: "M6.5 5.5h11a1 1 0 0 1 1 1v11a1 1 0 0 1-1 1h-11a1 1 0 0 1-1-1v-11a1 1 0 0 1 1-1Z",
  steer: "M4 5v8a3 3 0 0 0 3 3h5M9 13l3 3-3 3M13 7h8M17 3v8",
  down: "m6 9 6 6 6-6",
  check: "M4 12l5 5L20 6",
  shield: "M12 3 4.5 6v5c0 5 4 8 7.5 10 3.5-2 7.5-5 7.5-10V6L12 3ZM9 12l2 2 4-4",
  arrow: "M4 12h16m-6-6 6 6-6 6",
}
export const icon = (name: string) =>
  `<svg class="glyph ${name}" viewBox="0 0 24 24" aria-hidden="true"><path d="${strokes[name]}"/></svg>`

// Engraved contours for idle surfaces. No synthetic desktop content.
const tide = Array.from({ length: 13 }, (_, i) =>
  `<path d="M0 ${60 + i * 2} C42 ${60 - i},63 ${14 + i * 4},115 ${52 + i * 2} S195 ${82 - i * 3},240 ${47 + i * 1.8}" opacity="${0.22 + i / 28}"/>`
).join("")
export const windowStack = `<svg class="windowStack" viewBox="0 0 240 116" fill="none" stroke="currentColor" stroke-linejoin="round" aria-hidden="true">
  <g stroke-width=".65" opacity=".58">${tide}</g>
  <g transform="translate(0 20) skewY(-7)" fill="var(--window)">
    <rect x="91" y="17" width="80" height="53" rx="4" opacity=".55"/>
    <rect x="80" y="24" width="80" height="53" rx="4" opacity=".85"/>
    <g class="frontWindow">
      <rect x="69" y="31" width="80" height="53" rx="4"/>
      <path d="M69 41H149 M76 36h2m3 0h2m3 0h2" opacity=".72"/>
      <g transform="translate(70 44) scale(.325)" stroke-width="1.8" fill="none">${tide}</g>
      <path d="M126 69l14 7-6 1.5-2 6Z" fill="currentColor"/>
    </g>
  </g>
</svg>`

export function vignette(glyph: string) {
  const rings = Array.from({length: 16}, (_, i) =>
    `<ellipse cx="120" cy="58" rx="48" ry="21" transform="rotate(${i*5 - 38} 120 58)" opacity="${0.18 + i/40}"/>`
  ).join("")
  return `<div class="vignette" aria-hidden="true"><svg viewBox="0 0 240 116" fill="none" stroke="currentColor" stroke-width=".7">${glyph === "check" ? rings : tide}</svg>${icon(glyph)}</div>`
}
