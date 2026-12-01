import { chromium } from 'playwright-core'
import { rows } from '../lib/db.mjs'
const UA = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36'
const done = rows("select id,url,left(content_text,80) t,tags from tool_web_post where content_text is not null and content_text<>'' and video_url like 'http%' order by id desc limit 3")
const pend = rows("select id,url,null,null from tool_web_post where content_text is null or content_text='' order by id limit 3")
const list = done.concat(pend)
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const ctx = await b.newContext({ userAgent: UA, viewport: { width: 1280, height: 900 } })
const p = await ctx.newPage()
for (const [id, url, dbText, dbTags] of list) {
  const t0 = Date.now()
  let html = '', status = 0, err = ''
  try {
    const r = await fetch(url, { headers: { 'user-agent': UA, accept: 'text/html' }, signal: AbortSignal.timeout(20000) })
    status = r.status
    html = await r.text()
  } catch (e) { err = String(e.message).slice(0, 60) }
  const tFetch = Date.now() - t0
  if (err) { console.log(id, 'FETCH-ERR', err); continue }
  const t1 = Date.now()
  await p.setContent(html, { waitUntil: 'domcontentloaded', timeout: 15000 })
  const ext = await p.evaluate(() => {
    let box = null, best = -1
    document.querySelectorAll('.post-content, .post, article, .entry-content').forEach((el) => {
      const score = el.querySelectorAll('p').length + el.querySelectorAll('img').length * 2
      if (score > best) { best = score; box = el }
    })
    const texts = []
    if (box) for (const el of box.querySelectorAll('p, h2, h3, blockquote')) {
      const t = (el.textContent || '').replace(/\s+/g, ' ').trim()
      if (!t || t.length < 10) continue
      texts.push(t)
      if (/(关键词|关键字)\s*[:：]/.test(t)) break
      if (texts.length >= 40) break
    }
    let full = ''
    const m = document.querySelector('meta[property="article:published_time"]')
    if (m) full = m.getAttribute('content') || ''
    const tags = []
    for (const a of document.querySelectorAll('.keywords a, a[href*="/tag/"]')) {
      const t = (a.textContent || '').trim()
      if (t && t.length <= 32 && !t.includes(',')) tags.push(t)
    }
    let imgs = 0
    for (const el of document.querySelectorAll('.post-content img')) { const s = el.getAttribute('src') || ''; if (s.startsWith('data:image/') && s.length > 20000) imgs++ }
    return { texts: texts.length, first: (texts[0] || '').slice(0, 50), full: full.slice(0, 19), tags: tags.slice(0, 4), imgs, m3u8: (document.documentElement.outerHTML.match(/m3u8/g) || []).length }
  })
  const tSet = Date.now() - t1
  console.log(JSON.stringify({ id, status, tFetch, tSet, len: html.length, ...ext, dbText: dbText || null, dbTags: dbTags || null }))
}
await b.close()