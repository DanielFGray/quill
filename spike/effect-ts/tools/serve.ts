/**
 * A static file server for the browser host, so `net` has something to talk to
 * and the browser binding is exercised rather than asserted about.
 */
const root = new URL("../data/", import.meta.url).pathname
const port = Number(process.env.PORT ?? 8787)

Bun.serve({
  port,
  async fetch(req) {
    const path = new URL(req.url).pathname.replace(/^\/+/, "")
    const file = Bun.file(`${root}${path}`)
    if (!(await file.exists())) {
      return new Response(`no such document: ${path}`, { status: 404 })
    }
    return new Response(file, { headers: { "content-type": "application/json" } })
  }
})

process.stderr.write(`serving ${root} on http://localhost:${port}/\n`)