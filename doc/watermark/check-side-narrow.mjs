import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1000, height: 760 } })
const errs = []
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 100)) })
await page.addInitScript(() => { try { localStorage.setItem('qt-player-side-open', '1') } catch (e) {} })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1000)
const s1 = await page.evaluate(() => { const side = document.querySelector('.mpn-side'), tog = document.querySelector('.mpn-side-toggle'); const r = tog.getBoundingClientRect(); return { sideShown: side ? getComputedStyle(side).display !== 'none' : null, tog: [Math.round(r.x), Math.round(r.y)], pref: localStorage.getItem('qt-player-side-open'), label: tog.getAttribute('aria-label') } })
console.log('narrow-initial', JSON.stringify(s1))
// 在窄屏点开 → 不应写回偏好
const pt = await page.evaluate(() => { const r = document.querySelector('.mpn-side-toggle').getBoundingClientRect(); return { x: r.x + 10, y: r.y + 32 } })
await page.mouse.move(pt.x, pt.y); await page.waitForTimeout(300); await page.mouse.click(pt.x, pt.y)
await page.waitForTimeout(500)
console.log('narrow-opened', JSON.stringify(await page.evaluate(() => { const side = document.querySelector('.mpn-side'); return { sideShown: side ? getComputedStyle(side).display !== 'none' : null, pref: localStorage.getItem('qt-player-side-open') } })))
console.log('errors', errs.length)
await b.close()
