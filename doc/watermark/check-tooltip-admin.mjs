import { chromium } from 'playwright-core'

const rows = Array.from({ length: 12 }, (_, i) => ({
  id: 1000 + i,
  title: 'AI成人短剧 老丈人走后我成为了一家之主第1-12集 老丈人媳妇因兴奋过头当场心梗 岳母老婆妹妹全被拿下轮流榨精-' + (12 - i) + '.mp4',
  relPath: '每日大赛/AI成人短剧 老丈人走后我成为了一家之主第1-12集 老丈人媳妇因兴奋过头当场心梗 岳母老婆妹妹全被拿下轮流榨精-' + (12 - i) + '.mp4',
  folder: '每日大赛',
  dur: 222 + i,
  size: 78900000 + i * 1000,
  vcodec: 'h264',
  width: 1280, height: 720,
  rating: 'general',
  hidden: 0,
  mtime: '2026-11-20 10:0' + (i % 10) + ':00',
  personText: '素人',
  studioText: '',
  tags: ['AI', 'AI成人短剧', 'AI短剧', '乱伦', '兄妹乱伦', '母子乱伦', '每日大赛', '老丈人走后我成为了一家之主第1-12集'].map((n, j) => ({ id: j + 1, name: n, color: '' })),
  posterSource: 'file'
}))

const tag = process.argv[2] || 'before'
const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } })
await ctx.addCookies([{ name: 'Admin-Token', value: 'repro-token', domain: 'localhost', path: '/' }])
const page = await ctx.newPage()
const errs = []
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 160)) })
await page.route('**/dev-api/**', async (route) => {
  const url = route.request().url()
  const json = (o) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(o) })
  if (url.includes('/getInfo')) return json({ code: 200, msg: 'ok', user: { userId: 1, userName: 'admin', nickName: 'admin' }, roles: ['admin'], permissions: ['*:*:*'] })
  if (url.includes('/getRouters')) return json({ code: 200, msg: 'ok', data: [{ name: 'Media', path: '/media', hidden: false, redirect: 'noRedirect', component: 'Layout', alwaysShow: true, meta: { title: '媒体管理', icon: 'video', noCache: false, link: null }, children: [{ name: 'MediaLibrary', path: 'index', hidden: false, component: 'media/index', meta: { title: '媒体库', icon: '', noCache: false, link: null } }] }] })
  if (/\/api\/media\/admin\/videos(\?|$)/.test(url)) return json({ code: 200, msg: 'ok', rows, total: rows.length })
  return json({ code: 200, msg: 'ok', rows: [], total: 0, data: {} })
})

await page.goto('http://localhost:5174/media/index', { waitUntil: 'load' })
await page.waitForSelector('.el-table__row', { timeout: 40000 })
await page.waitForTimeout(900)

const diag = () => page.evaluate(() => {
  const tables = [...document.querySelectorAll('.el-table')]
  return { tables: tables.length, rowsPerTable: tables.map(t => t.querySelectorAll('tr.el-table__row').length), allRows: document.querySelectorAll('.el-table__row').length }
})

const cellOf = (idx) => page.evaluate((idx) => {
  try {
    const tables = [...document.querySelectorAll('.el-table')]
    const t = tables[0]
    if (!t) return { err: 'no-table', tables: tables.length, body: document.body.innerText.replace(/\s+/g, ' ').slice(0, 80) }
    const trs = [...t.querySelectorAll('tr.el-table__row')]
    const r = trs[idx]
    if (!r) return { err: 'no-row', trsLen: trs.length, idxVal: idx, idxType: typeof idx, isArr: Array.isArray(trs), first: String(trs[0] && trs[0].tagName), keys: Object.keys(trs).slice(0, 4) }
    const head = [...t.querySelectorAll('.el-table__header th')].map(x => (x.innerText || '').trim())
    const ci = head.indexOf('路径')
    const td = [...r.querySelectorAll('td')][ci]
    const b = td.getBoundingClientRect()
    return { x: Math.round(b.left + 60), y: Math.round(b.top + b.height / 2), top: Math.round(b.top), left: Math.round(b.left), h: Math.round(b.height), ci }
  } catch (e) { return { err: String(e).slice(0, 120) } }
}, idx)

const readPop = () => page.evaluate(() => {
  const p = [...document.querySelectorAll('.el-popper')].filter(e => getComputedStyle(e).display !== 'none' && e.getBoundingClientRect().height > 0).pop()
  if (!p) return null
  const b = p.getBoundingClientRect()
  const cs = getComputedStyle(p)
  return { top: Math.round(b.top), left: Math.round(b.left), w: Math.round(b.width), h: Math.round(b.height), display: cs.display, text: (p.textContent || '').slice(0, 30) }
})

console.log('DIAG', JSON.stringify(await diag()))
for (const idx of [0, 5]) {
  const c = await cellOf(idx)
  if (c.err) { console.log('CELLOF-FAIL', idx, JSON.stringify(c)); continue }
  await page.mouse.move(5, 780); await page.waitForTimeout(300)
  await page.mouse.move(c.x, c.y); await page.waitForTimeout(600)
  const pop = await readPop()
  console.log(JSON.stringify({ row: idx, cellTop: c.top, cellLeft: c.left, cellH: c.h, popper: pop }))
  if (idx === 0) await page.screenshot({ path: 'E:/111/project/QTools/tmp/tooltip-' + tag + '.png' })
}
console.log('CONSOLE-ERRORS', errs.slice(0, 4).join(' | '))
await browser.close()
