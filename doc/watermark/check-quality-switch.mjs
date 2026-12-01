import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
const reqs = []
page.on('request', r => { const u = r.url(); if (u.includes('/api/media/stream')) reqs.push(u.replace('http://localhost', '')) })
const errs = []
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 160)) })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1200)
const read = () => page.evaluate(() => {
  const v = document.querySelector('video')
  const label = document.querySelector('.qtp-time') && document.querySelector('.qtp-time').textContent.trim()
  const q = document.querySelector('.qtp-qsel') && document.querySelector('.qtp-qsel').value
  return { ct: v && +v.currentTime.toFixed(1), paused: v && v.paused, label, q, err: (document.querySelector('.qtp-hint-error') || {}).textContent || '' }
})
// 播起来，定位到 1:25
await page.evaluate(() => { const v = document.querySelector('video'); v.currentTime = 85; v.play() })
await page.waitForTimeout(1200)
console.log('before', JSON.stringify(await read()))
// 切 720
await page.selectOption('.qtp-qsel', '720')
await page.waitForTimeout(2500)
console.log('after720', JSON.stringify(await read()))
console.log('streams', JSON.stringify(reqs.slice(-3)))
// 回到原画
await page.selectOption('.qtp-qsel', 'orig')
await page.waitForTimeout(2500)
console.log('afterOrig', JSON.stringify(await read()))
console.log('errors', errs.length, errs.slice(0, 3))
await b.close()
