import { chromium } from 'playwright-core'
const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio', '--no-sandbox'] })
const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
await page.goto('http://localhost/tool/mrds', { waitUntil: 'domcontentloaded' })
await page.waitForTimeout(1800)
await page.click('.mr-dl-toggle')
let last = '', shot = false
const t0 = Date.now()
while (Date.now() - t0 < 75000) {
  let cur = []
  try { cur = await page.locator('.mr-dl-state').allInnerTexts() } catch {}
  const j = cur.join(' | ')
  if (j !== last) { console.log('t+' + Math.round((Date.now() - t0) / 1000) + 's ' + JSON.stringify(cur)); last = j }
  if (!shot && cur.some((s) => /补段\s*\d+\s*\//.test(s))) {
    await page.screenshot({ path: 'E:/111/project/QTools/tmp/dl-real-seg.png' })
    console.log('SHOT tmp/dl-real-seg.png')
    shot = true
  }
  await page.waitForTimeout(300)
}
await browser.close()
