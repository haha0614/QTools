import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1000)
const bar = await page.$('.qtp-scrub-main'); const bb = await bar.boundingBox()
await page.evaluate(() => { const v = document.querySelector('video'); v.pause() })
for (const [t, name] of [[88, 'v88'], [49, 'v49']]) {
  await page.evaluate((tt) => { const v = document.querySelector('video'); v.currentTime = tt }, t)
  await page.waitForTimeout(900)
  const frame = await page.evaluate(() => { const v = document.querySelector('.qtp-video, video'); const r = v.getBoundingClientRect(); return { x: r.x, y: r.y, w: r.width, h: r.height, ct: v.currentTime } })
  await page.screenshot({ path: 'E:/111/project/QTools/tmp/' + name + '.png', clip: { x: frame.x, y: frame.y, width: frame.w, height: frame.h } })
  console.log(name, JSON.stringify(frame))
}
await b.close()
