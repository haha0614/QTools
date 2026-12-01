import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
const reqs = []
page.on('request', r => { const u = r.url(); if (u.includes('/api/media/stream')) reqs.push(u.split('?')[1]) })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1000)
const read = () => page.evaluate(() => {
  const v = document.querySelector('video')
  return { label: document.querySelector('.qtp-time').textContent.trim(), paused: v.paused, q: document.querySelector('.qtp-qsel').value }
})
await page.selectOption('.qtp-qsel', '720')
await page.waitForTimeout(2000)
await page.evaluate(() => { const v = document.querySelector('video'); v.currentTime = 20 })
await page.waitForTimeout(1200)
await page.evaluate(() => document.querySelector('video').pause())
await page.waitForTimeout(400)
console.log('paused-before', JSON.stringify(await read()))
await page.selectOption('.qtp-qsel', '480')
await page.waitForTimeout(2500)
console.log('paused-after', JSON.stringify(await read()))
console.log('last-stream', reqs[reqs.length - 1])
await b.close()
