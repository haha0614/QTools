import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
const errs = []
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 160)) })
await page.goto('http://localhost/tool/mrds', { waitUntil: 'networkidle' })
await page.waitForSelector('.mr-card', { timeout: 25000 })
await page.locator('.mr-card').first().click()
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1500)
const bb = await (await page.$('.qtp-scrub-main')).boundingBox()
if (bb) {
  await page.mouse.move(bb.x + bb.width * 0.4, bb.y + bb.height / 2)
  await page.waitForTimeout(800)
}
const state = await page.evaluate(() => ({
  card: !!document.querySelector('.qtp-sprite-card'),
  frame: !!document.querySelector('.qtp-sprite-frame'),
  clip: !!document.querySelector('.qtp-sprite-clip'),
  shot: !!document.querySelector('.qtp-sprite-shot'),
  mk: document.querySelectorAll('.qtp-mk').length,
  bar: !!document.querySelector('.qtp-scrub-main')
}))
console.log('daily', JSON.stringify(state), 'errors', errs.length, errs.slice(0, 3))
await b.close()
