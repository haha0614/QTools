import { chromium } from 'playwright-core'
const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio', '--no-sandbox', '--autoplay-policy=no-user-gesture-required'] })
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } })
const bad = []
page.on('response', (r) => { if (r.url().includes('/hls/2/') && r.status() >= 400) bad.push(r.status() + ' ' + r.url().slice(-40)) })
const errs = []
page.on('console', (m) => { if (m.type() === 'error') errs.push(m.text().slice(0, 120)) })
await page.goto('http://localhost/tool/mrds/post/2', { waitUntil: 'domcontentloaded' })
await page.waitForTimeout(4000)
const vids = page.locator('video')
const n = await vids.count()
console.log('videos', n)
for (let i = 0; i < n; i += 1) {
  await vids.nth(i).evaluate((v) => { v.muted = true; v.play().catch(() => {}) })
}
await page.waitForTimeout(6000)
const states = []
for (let i = 0; i < n; i += 1) {
  states.push(await vids.nth(i).evaluate((v) => ({ t: Math.round(v.currentTime * 10) / 10, dur: Math.round(v.duration * 10) / 10, paused: v.paused, src: String(v.currentSrc || v.src).slice(0, 60) })))
}
console.log('states', JSON.stringify(states))
const body = (await page.locator('body').innerText()).replace(/\n+/g, ' | ')
console.log('retryText', /重新签名|重试/.test(body) ? body.match(/.{0,30}(重新签名|重试).{0,20}/)[0] : '(无)')
console.log('bad', JSON.stringify(bad))
console.log('errs', JSON.stringify(errs.slice(0, 4)))
await page.screenshot({ path: 'E:/111/project/QTools/tmp/post2-play.png' })
await browser.close()
