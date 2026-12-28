// Transfer offers carry a digest and size. Infer media locally and keep
// unrecognized files binary. HTML identification is for the inert preview.
export async function receivedFile(blob: Blob, id: string, preview = false) {
  const data = new Uint8Array(await blob.slice(0, 512).arrayBuffer())
  const h = String.fromCharCode(...data)
  let type = "application/octet-stream",
    ext = "bin"
  if (h.startsWith("PK\x03\x04") || h.startsWith("PK\x05\x06")) {
    type = "application/zip"
    ext = "zip"
  } else if (h.startsWith("\x89PNG")) {
    type = "image/png"
    ext = "png"
  } else if (h.startsWith("\xff\xd8\xff")) {
    type = "image/jpeg"
    ext = "jpg"
  } else if (h.startsWith("GIF8")) {
    type = "image/gif"
    ext = "gif"
  } else if (h.startsWith("RIFF") && h.slice(8, 12) === "WEBP") {
    type = "image/webp"
    ext = "webp"
  } else if (h.slice(4, 8) === "ftyp") {
    type = "video/mp4"
    ext = "mp4"
  } else if (h.startsWith("\x1a\x45\xdf\xa3")) {
    type = "video/webm"
    ext = "webm"
  } else if (preview && /^\s*<(?:!doctype html|html|main|body)\b/i.test(h)) ext = "html"
  return new File([blob], id + "." + ext, { type })
}
