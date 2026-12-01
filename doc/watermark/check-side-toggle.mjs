import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
const errs = []
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 120)) })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1000)
const geo = async (tag) => {
  const o = await page.evaluate(() => {
    const side = document.querySelector('.mpn-side')
    const tog = document.querySelector('.mpn-side-toggle')
    const stage = document.querySelector('.mpn-stage')
    const r = (el) => el ? { x: Math.round(el.getBoundingClientRect().x), y: Math.round(el.getBoundingClientRect().y), w: Math.round(el.getBoundingClientRect().width), h: Math.round(el.getBoundingClientRect().height) } : null
    return {
      side: side ? { shown: getComputedStyle(side).display !== 'none', ...r(side) } : null,
      tog: tog ? { ...r(tog), op: +getComputedStyle(tog).opacity, text: tog.textContent.trim(), pressed: tog.getAttribute('aria-pressed'), label: tog.getAttribute('aria-label') } : null,
      stage: r(stage),
      pref: localStorage.getItem('qt-player-side-open'),
    }
  })
  console.log(tag, JSON.stringify(o))
}
await geo('open-default')
// 指针进信息栏（栏内 100px 处）→ 竖条浮出
const side = await page.evaluate(() => { const s = document.querySelector('.mpn-side').getBoundingClientRect(); return { x: s.x + 120, y: s.y + 300 } })
await page.mouse.move(side.x, side.y)
await page.waitForTimeout(400)
await geo('hover-side')
// 点竖条 → 收起
const togPt = await page.evaluate(() => { const t = document.querySelector('.mpn-side-toggle').getBoundingClientRect(); return { x: t.x + 10, y: t.y + 32 } })
await page.mouse.move(togPt.x, togPt.y)
await page.waitForTimeout(300)
await geo('hover-toggle')
await page.mouse.click(togPt.x, togPt.y)
await page.waitForTimeout(500)
await geo('after-collapse')
// 刷新 → 仍收起
await page.reload({ waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1200)
await geo('after-reload')
// 移指针到画面右侧边缘 → 竖条浮出 → 点开
const vp = { x: 1200, y: 400 }
await page.mouse.move(vp.x, vp.y)
await page.waitForTimeout(300)
await page.mouse.click(vp.x, vp.y)
await page.waitForTimeout(500)
await geo('after-expand')
console.log('errors', errs.length, errs.slice(0, 3))
await b.close()
