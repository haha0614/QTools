import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
const errs = []
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 120)) })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1000)
const state = async (tag) => console.log(tag, JSON.stringify(await page.evaluate(() => {
  const side = document.querySelector('.mpn-side'), tog = document.querySelector('.mpn-side-toggle'), stage = document.querySelector('.mpn-stage')
  const r = el => { const b = el.getBoundingClientRect(); return [Math.round(b.x), Math.round(b.y), Math.round(b.width), Math.round(b.height)] }
  return { sideShown: side ? getComputedStyle(side).display !== 'none' : null, side: side ? r(side) : null, tog: r(tog), op: +getComputedStyle(tog).opacity, text: tog.textContent.trim(), stageW: Math.round(stage.getBoundingClientRect().width), pref: localStorage.getItem('qt-player-side-open') }
})))
// 收起态起点（上轮已存 '0'，这里先确保：如果展开就先收起）
const ensure = await page.evaluate(() => { const t = document.querySelector('.mpn-side-toggle'); return t.classList.contains('is-open') })
if (ensure) { const t = await page.evaluate(() => { const r = document.querySelector('.mpn-side-toggle').getBoundingClientRect(); return { x: r.x + 10, y: r.y + 32 } }); await page.mouse.move(t.x, t.y); await page.waitForTimeout(250); await page.mouse.click(t.x, t.y); await page.waitForTimeout(450) }
await state('collapsed')
// 指针移到收起态竖条（贴右边缘）→ 浮出 → 点击展开
const pt = await page.evaluate(() => { const r = document.querySelector('.mpn-side-toggle').getBoundingClientRect(); return { x: r.x + 10, y: r.y + 32 } })
await page.mouse.move(pt.x, pt.y)
await page.waitForTimeout(350)
await state('hover-collapsed-toggle')
await page.mouse.click(pt.x, pt.y)
await page.waitForTimeout(550)
await state('after-expand')
// 刷新 → 保持展开
await page.reload({ waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1200)
await state('reload')
console.log('errors', errs.length, errs.slice(0, 3))
await b.close()
