import { chromium } from 'playwright-core'
const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio', '--no-sandbox'] })
const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } })
const page = await ctx.newPage()
const errs = []
page.on('console', (m) => { if (m.type() === 'error') errs.push(m.text().slice(0, 160)) })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'domcontentloaded' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(2500)
const info = await page.evaluate(() => {
  const ticks = [...document.querySelectorAll('.qtp-mk')]
  const ls = Object.keys(localStorage).filter((k) => k.indexOf('ms.marks') === 0)
  return { ticks: ticks.length, aria: ticks.map((t) => t.getAttribute('aria-label')), ls }
})
console.log(JSON.stringify(info))
console.log('errors:', errs.length ? errs.slice(0, 3).join(' | ') : '0')
await browser.close()
