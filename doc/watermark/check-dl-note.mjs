import { chromium } from 'playwright-core'

const rows = [
  { id: 1, postId: 101, mode: 'media', kind: 'video', state: 'importing', percent: 71, note: '补段 3/12', title: '多段样本A', createdAt: '2026-11-22 14:30:00' },
  { id: 2, postId: 102, mode: 'media', kind: 'video', state: 'importing', percent: 95, note: '补段完成 12/12', title: '多段样本B', createdAt: '2026-11-22 14:20:00' },
  { id: 3, postId: 103, mode: 'local', kind: 'video', state: 'done', percent: 100, title: '单段样本', createdAt: '2026-11-22 14:10:00' }
]
const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio', '--no-sandbox'] })
const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
await page.route('**/api/tool/web/download-records*', (route) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ code: 200, msg: 'ok', data: { rows } }) }))
await page.goto('http://localhost/tool/mrds', { waitUntil: 'domcontentloaded' })
await page.waitForTimeout(2500)
await page.click('.mr-dl-toggle')
await page.waitForTimeout(900)
const states = await page.locator('.mr-dl-state').allInnerTexts()
const titles = await page.locator('.mr-dl-title').allInnerTexts()
console.log(JSON.stringify({ states, titles }, null, 1))
await page.screenshot({ path: 'E:/111/project/QTools/tmp/dl-note.png' })
await browser.close()
