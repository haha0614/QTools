import { chromium } from 'playwright-core'
const rows = Array.from({ length: 12 }, (_, i) => ({
  id: 1000 + i,
  title: 'T' + (12 - i),
  relPath: '每日大赛/AI成人短剧 老丈人走后我成为了一家之主第1-12集 老丈人媳妇因兴奋过头当场心梗 岳母老婆妹妹全被拿下轮流榨精-' + (12 - i) + '.mp4',
  folder: '每日大赛', dur: 222 + i, size: 78900000, vcodec: 'h264', width: 1280, height: 720,
  rating: 'general', hidden: 0, mtime: '2026-11-20 10:00:00', personText: '素人', studioText: '',
  tags: ['AI','AI成人短剧','AI短剧','乱伦','兄妹乱伦','母子乱伦','每日大赛','老丈人走后我成为了一家之主第1-12集'].map((n,j)=>({id:j+1,name:n,color:''})),
  posterSource: 'file'
}))
const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } })
await ctx.addCookies([{ name: 'Admin-Token', value: 'repro-token', domain: 'localhost', path: '/' }])
const page = await ctx.newPage()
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
const res = await page.evaluate((idx) => {
  const t = document.querySelectorAll('.el-table')[0]
  const trs = [...t.querySelectorAll('tr.el-table__row')]
  const head = [...t.querySelectorAll('.el-table__header th')].map(x => (x.innerText || '').trim())
  return { tag: t.tagName, cls: t.className.slice(0, 40), trsLen: trs.length, head, idx }
}, 0)
console.log(JSON.stringify(res).slice(0, 800))
await browser.close()
