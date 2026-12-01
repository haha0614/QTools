import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1200)
const bb = await (await page.$('.qtp-scrub-main')).boundingBox()
const y = bb.y + bb.height / 2
for (const r of [0.9, 0.5]) {
  await page.mouse.move(bb.x + bb.width * r - 3, y)
  await page.waitForTimeout(900)
  await page.mouse.move(bb.x + bb.width * r, y)
  await page.waitForTimeout(900)
  const info = await page.evaluate(() => {
    const card = document.querySelector('.qtp-sprite-card').getBoundingClientRect()
    const img = document.querySelector('.qtp-sprite-frame')
    const clip = document.querySelector('.qtp-sprite-clip')
    return { x: card.x, y: card.y, w: card.width, h: card.height, src: img && img.getAttribute('src'), complete: img && img.complete, nat: img && img.naturalWidth, clipT: clip && +clip.currentTime.toFixed(2) }
  })
  console.log('r', r, JSON.stringify(info))
  await page.screenshot({ path: 'E:/111/project/QTools/tmp/fc2-' + Math.round(r * 100) + '.png', clip: { x: info.x, y: info.y, width: info.w, height: info.h } })
}
await b.close()
