import { chromium } from 'playwright-core'
const users = Array.from({ length: 6 }, (_, i) => ({
  userId: 100 + i, userName: 'admin' + i, nickName: '超长的昵称用来触发溢出提示-' + '很长的名字'.repeat(4) + '-' + i,
  dept: { deptName: '青兔工具箱' }, email: 'a@b.c', phonenumber: '13800000000', status: '0', createTime: '2026-11-20 10:00:00'
}))
const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } })
await ctx.addCookies([{ name: 'Admin-Token', value: 'repro-token', domain: 'localhost', path: '/' }])
const page = await ctx.newPage()
await page.route('**/*', async (route) => {
  const p = new URL(route.request().url()).pathname
  const json = (o) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(o) })
  if (p === '/getInfo') return json({ code: 200, msg: 'ok', user: { userId: 1, userName: 'admin', nickName: 'admin' }, roles: ['admin'], permissions: ['*:*:*'] })
  if (p === '/getRouters') return json({ code: 200, msg: 'ok', data: [{ name: 'System', path: '/system', hidden: false, redirect: 'noRedirect', component: 'Layout', alwaysShow: true, meta: { title: '系统管理', icon: 'system', noCache: false, link: null }, children: [{ name: 'User', path: 'user', hidden: false, component: 'system/user/index', meta: { title: '用户管理', icon: 'user', noCache: false, link: null } }] }] })
  if (p === '/system/user/list') return json({ code: 200, msg: 'ok', rows: users, total: users.length })
  if (p.startsWith('/api/') || p.startsWith('/system/') || p.startsWith('/monitor/')) return json({ code: 200, msg: 'ok', rows: [], total: 0, data: {} })
  return route.continue()
})
await page.goto('http://localhost/admin-ui/system/user', { waitUntil: 'load' })
await page.waitForSelector('.el-table__row', { timeout: 40000 })
await page.waitForTimeout(800)
const info = await page.evaluate(() => {
  const t = document.querySelectorAll('.el-table')[0]
  const trs = [...t.querySelectorAll('tr.el-table__row')]
  const head = [...t.querySelectorAll('.el-table__header th')].map(x => (x.innerText || '').trim())
  const ci = head.indexOf('用户昵称')
  const td = [...trs[0].querySelectorAll('td')][ci]
  const b = td.getBoundingClientRect()
  return { rows: trs.length, head: head.slice(0, 8), ci, top: Math.round(b.top), x: Math.round(b.left + 40), y: Math.round(b.top + b.height / 2) }
})
await page.mouse.move(5, 700); await page.waitForTimeout(250)
await page.mouse.move(info.x, info.y); await page.waitForTimeout(600)
const pop = await page.evaluate(() => {
  const p = [...document.querySelectorAll('.el-popper')].filter(e => getComputedStyle(e).display !== 'none' && e.getBoundingClientRect().height > 0).pop()
  if (!p) return null
  const b = p.getBoundingClientRect()
  return { top: Math.round(b.top), h: Math.round(b.height), offsetParent: p.offsetParent ? p.offsetParent.className : null, text: (p.textContent || '').slice(0, 20) }
})
console.log('USER-PAGE', JSON.stringify({ rows: info.rows, ci: info.ci, cellTop: info.top, pop }))
await page.screenshot({ path: 'E:/111/project/QTools/tmp/tooltip-user-page.png' })
await browser.close()
