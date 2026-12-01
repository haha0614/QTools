import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
const errs = []
page.on('console', m => { if (m.type() === 'error') errs.push(m.text().slice(0, 200)) })
await page.goto('http://localhost/tool/mrds', { waitUntil: 'networkidle' })
await page.waitForTimeout(2500)
console.log('url', page.url(), 'title', await page.title())
console.log('body', (await page.evaluate(() => document.body.innerText)).slice(0, 300).replace(/\n/g, ' | '))
console.log('grow', await page.evaluate(() => document.querySelectorAll('.mr-grow').length), 'card', await page.evaluate(() => document.querySelectorAll('.mr-card').length))
console.log('errors', errs.slice(0, 4))
await b.close()
