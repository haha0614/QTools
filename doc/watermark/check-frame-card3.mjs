import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 }, deviceScaleFactor: 2 })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1200)
const bb = await (await page.$('.qtp-scrub-main')).boundingBox()
const y = bb.y + bb.height / 2
await page.mouse.move(bb.x + bb.width * 0.9, y)
await page.waitForTimeout(1200)
const info = await page.evaluate(() => {
  const img = document.querySelector('.qtp-sprite-frame')
  const r = img.getBoundingClientRect()
  const cs = getComputedStyle(img)
  const clip = document.querySelector('.qtp-sprite-clip')
  return { src: img.getAttribute('src'), rect: { x: r.x, y: r.y, w: r.width, h: r.height }, objectFit: cs.objectFit, opacity: cs.opacity, zIndex: cs.zIndex, transform: cs.transform, clipOpacity: clip ? getComputedStyle(clip).opacity : null, clipSrc: clip && clip.getAttribute('src'), clipRect: clip && (() => { const q = clip.getBoundingClientRect(); return { x: q.x, y: q.y, w: q.width, h: q.height } })() }
})
console.log(JSON.stringify(info))
const card = await page.evaluate(() => { const c = document.querySelector('.qtp-sprite-card').getBoundingClientRect(); return { x: c.x, y: c.y, w: c.width, h: c.height } })
await page.screenshot({ path: 'E:/111/project/QTools/tmp/fc3-90.png', clip: { x: card.x, y: card.y, width: card.w, height: card.h } })
await b.close()
