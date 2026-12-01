import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const p = await b.newPage({ viewport: { width: 1280, height: 800 } })
await p.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'load' })
await p.waitForTimeout(3000)
const box = await p.$eval('.qtp-scrub-main', (el) => { const r = el.getBoundingClientRect(); return { x: r.x, y: r.y, w: r.width, h: r.height } })
for (const [r, t] of [[0.33, 32.5], [0.9, 88.7]]) {
  await p.mouse.move(box.x + box.w * r, box.y + box.h / 2)
  await p.waitForTimeout(600)
  const card = await p.$('.qtp-sprite-card')
  await card.screenshot({ path: 'E:/111/project/QTools/tmp/clip-' + r + '.png' })
  await p.mouse.move(640, 200)
  await p.evaluate((tt) => { const v = document.querySelector('.qtp video'); v.currentTime = tt }, t)
  await p.waitForTimeout(900)
  const vid = await p.$('.qtp video')
  await vid.screenshot({ path: 'E:/111/project/QTools/tmp/vid-' + r + '.png' })
}
await b.close()
