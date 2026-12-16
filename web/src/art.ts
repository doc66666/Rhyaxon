import source from "../../assets/beacons.svg"

// Reuse the project's two beacons, with classes rather than duplicate SVG IDs.
export const beacons = source
  .replace(/ id=/g, " class=")
  .replaceAll("#0B2A59", "currentColor")
  .replace(/<svg [^>]+>/, '<svg class="mark" aria-hidden="true" viewBox="-12 -12 624 409">')
  .replace(/<title>.*?<\/title>/, "")

const strokes: Record<string, string> = {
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
