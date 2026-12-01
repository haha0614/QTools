import { chromium } from 'playwright-core'

const rows = Array.from({ length: 12 }, (_, i) => ({
  id: 1000 + i,
  title: 'AI成人短剧 老丈人走后我成为了一家之主第1-12集 老丈人媳妇因兴奋过头当场心梗 岳母老婆妹妹全被拿下轮流榨精-' + (12 - i) + '.mp4',
  relPath: '每日大赛/AI成人短剧 老丈人走后我成为了一家之主第1-12集 老丈人媳妇因兴奋过头当场心梗 岳母老婆妹妹全被拿下轮流榨精-' + (12 - i) + '.mp4',
  folder: '每日大赛', dur: 222 + i, size: 78900000, vcodec: 'h264', width: 1280, height: 720,
  rating: 'general', hidden: 0, mtime: '2026-11-20 10:00:00', personText: '素人', studioText: '',
  tags: ['AI','AI成人短剧','AI短剧','乱伦','兄妹乱伦','母子乱伦','每日大赛','老丈人走后我成为了一家之主第1-12集'].map((n, j) => ({ id: j + 1, name: n, color: '' })),
  posterSource: 'file'
}))

const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } })
await ctx.addCookies([{ name: 'Admin-Token', value: 'repro-token', domain: 'localhost', path: '/' }])
const page = await ctx.newPage()
const errs = []
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 160)) })
await page.route('**/*', async (route) => {
  const u = new URL(route.request().url())
  const p = u.pathname
  const json = (o) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(o) })
  if (p === '/getInfo') return json({ code: 200, msg: 'ok', user: { userId: 1, userName: 'admin', nickName: 'admin' }, roles: ['admin'], permissions: ['*:*:*'] })
  if (p === '/getRouters') return json({ code: 200, msg: 'ok', data: [{ name: 'Media', path: '/media', hidden: false, redirect: 'noRedirect', component: 'Layout', alwaysShow: true, meta: { title: '媒体管理', icon: 'video', noCache: false, link: null }, children: [{ name: 'MediaLibrary', path: 'index', hidden: false, component: 'media/index', meta: { title: '媒体库', icon: '', noCache: false, link: null } }] }] })
  if (p === '/api/media/admin/videos') return json({ code: 200, msg: 'ok', rows, total: rows.length })
  if (p.startsWith('/api/') || p.startsWith('/system/') || p.startsWith('/monitor/')) return json({ code: 200, msg: 'ok', rows: [], total: 0, data: {} })
  return route.continue()
})

await page.goto('http://localhost/admin-ui/media/index', { waitUntil: 'load' })
await page.waitForSelector('.el-table__row', { timeout: 40000 })
await page.waitForTimeout(900)

const info = await page.evaluate(() => {
  const t = document.querySelectorAll('.el-table')[0]
  const trs = [...t.querySelectorAll('tr.el-table__row')]
  const head = [...t.querySelectorAll('.el-table__header th')].map(x => (x.innerText || '').trim())
  const ci = head.indexOf('路径')
  const r = trs[0]
  const td = [...r.querySelectorAll('td')][ci]
  const b = td.getBoundingClientRect()
  return { rows: trs.length, ci, cell: { top: Math.round(b.top), left: Math.round(b.left), h: Math.round(b.height) }, x: Math.round(b.left + 60), y: Math.round(b.top + b.height / 2) }
})
await page.mouse.move(5, 780); await page.waitForTimeout(300)
await page.mouse.move(info.x, info.y); await page.waitForTimeout(600)
const pop = await page.evaluate(() => {
  const p = [...document.querySelectorAll('.el-popper')].filter(e => getComputedStyle(e).display !== 'none' && e.getBoundingClientRect().height > 0).pop()
  if (!p) return null
  const b = p.getBoundingClientRect()
  return { top: Math.round(b.top), left: Math.round(b.left), h: Math.round(b.height), offsetParent: p.offsetParent ? p.offsetParent.className : null, text: (p.textContent || '').slice(0, 24) }
})
console.log('PROD', JSON.stringify({ rows: info.rows, cell: info.cell, pop }))
await page.screenshot({ path: 'E:/111/project/QTools/tmp/tooltip-prod-after.png' })
console.log('CONSOLE-ERRORS', errs.slice(0, 4).join(' | '))
await browser.close()
