import { chromium } from 'playwright-core'
const ID = 'c11b1aed039e'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio', '--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
await page.goto('http://localhost/media#play=' + ID, { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1200)
const bb = await (await page.$('.qtp-scrub-main')).boundingBox()
const y = bb.y + bb.height / 2
for (const r of [0.9, 0.5]) {
  await page.mouse.move(bb.x + bb.width * r, y)
  await page.waitForTimeout(700)
  const card = await page.evaluate(() => { const c = document.querySelector('.qtp-sprite-card').getBoundingClientRect(); return { x: c.x, y: c.y, w: c.width, h: c.height } })
  await page.screenshot({ path: 'E:/111/project/QTools/tmp/frame-card-' + Math.round(r * 100) + '.png', clip: { x: card.x - 4, y: card.y - 4, width: card.w + 8, height: card.h + 8 } })
  console.log('shot', r, JSON.stringify(card))
}
await b.close()
