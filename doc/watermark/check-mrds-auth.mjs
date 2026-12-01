import { chromium } from 'playwright-core'

const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio', '--no-sandbox'] })
const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
await page.goto('http://localhost/tool/mrds', { waitUntil: 'domcontentloaded' })
await page.waitForTimeout(3500)
const ls = await page.evaluate(() => Object.entries(localStorage).map(([k, v]) => k + ' = ' + String(v).slice(0, 60)))
const cards = await page.locator('.mr-card').count()
const loginHints = await page.locator('text=登录').count()
console.log(JSON.stringify({ ls, cards, loginHints }, null, 1))
await browser.close()
