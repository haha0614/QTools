import { chromium } from 'playwright-core'

const CHROME = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
const VID = 'c11b1aed039e'
const browser = await chromium.launch({ executablePath: CHROME, headless: true, args: ['--mute-audio', '--no-sandbox'] })
const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 } })
const page = await ctx.newPage()
const errs = []
page.on('console', (m) => { if (m.type() === 'error') errs.push(m.text().slice(0, 180)) })
const hits = []
page.on('response', async (r) => {
  if (/\/api\/media\/video\/.*\/meta/.test(r.url())) hits.push(r.request().method() + ' ' + r.status() + ' ' + r.url().replace('http://localhost', ''))
})
await page.goto('http://localhost/media#play=' + VID, { waitUntil: 'domcontentloaded' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1200)
const btn = page.locator('button', { hasText: '加标记' }).first()
await btn.scrollIntoViewIfNeeded().catch(() => {})
await btn.click({ force: true }).catch((e) => console.log('click err', e.message.slice(0, 120)))
await page.waitForTimeout(2000)
const toast = await page.locator('.el-message, .toast, .mpn-toast').first().innerText().catch(() => '(none)')
console.log('meta calls:', JSON.stringify(hits))
console.log('toast:', toast.replace(/\s+/g, ' ').slice(0, 120))
console.log('errors:', errs.length ? errs.slice(0, 3).join(' | ') : '0')
await browser.close()
