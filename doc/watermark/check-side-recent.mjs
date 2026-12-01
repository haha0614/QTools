import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const ctx = await b.newContext({ viewport: { width: 1280, height: 800 } })
const page = await ctx.newPage()
const errs = []
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 120)) })
const open = async () => { await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' }); await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 }); await page.waitForTimeout(1200) }
await open()
// 播 12 秒后关闭播放层（Esc）→ 应留下 ms.pos.<id>
await page.evaluate(() => document.querySelector('video').play())
await page.waitForTimeout(12000)
await page.keyboard.press('Escape')
await page.waitForTimeout(1500)
const posKey = await page.evaluate(() => Object.fromEntries(Object.keys(localStorage).filter(k => k.startsWith('ms.pos.')).map(k => [k, localStorage.getItem(k)])))
console.log('pos-after-close', JSON.stringify(posKey))
// 侧栏折叠 → 刷新后仍折叠
await open()
await page.click('button:has-text("› 收起"), button[title*="收起"]', { timeout: 5000 }).catch(() => {})
await page.waitForTimeout(600)
const side1 = await page.evaluate(() => { const a = document.querySelector('.mpn-side'); return { visible: a ? getComputedStyle(a).display !== 'none' : null, ls: localStorage.getItem('qtp.side') } })
console.log('after-collapse', JSON.stringify(side1))
await page.reload({ waitUntil: 'networkidle' })
await page.waitForTimeout(2500)
const side2 = await page.evaluate(() => { const a = document.querySelector('.mpn-side'); return { present: !!a, visible: a ? getComputedStyle(a).display !== 'none' : null, ls: localStorage.getItem('qtp.side') } })
console.log('after-reload', JSON.stringify(side2))
// 展开回去
await page.evaluate(() => { const btn = Array.from(document.querySelectorAll('button')).find(b => b.textContent.includes('信息')); if (btn) btn.click() })
await page.waitForTimeout(600)
console.log('after-expand', JSON.stringify(await page.evaluate(() => { const a = document.querySelector('.mpn-side'); return { visible: a ? getComputedStyle(a).display !== 'none' : null, ls: localStorage.getItem('qtp.side') } })))
console.log('errors', errs.length, errs.slice(0, 3))
await b.close()
