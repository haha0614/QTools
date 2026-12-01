import { chromium } from 'playwright-core'
const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
await page.goto('http://localhost:5174/repro.html', { waitUntil: 'load' })
await page.waitForSelector('.el-table__row', { timeout: 30000 })
await page.waitForTimeout(400)

const read = (label) => page.evaluate((label) => {
  const rows = [...document.querySelectorAll('.el-table__body tbody tr.el-table__row')]
  const td = rows[0].querySelectorAll('td')[3]
  const c = td.getBoundingClientRect()
  const p = [...document.querySelectorAll('.el-popper')].filter(e => getComputedStyle(e).display !== 'none')[0]
  const pb = p ? p.getBoundingClientRect() : null
  return { label, cellTop: Math.round(c.top), cellLeft: Math.round(c.left), popTop: pb ? Math.round(pb.top) : null, popLeft: pb ? Math.round(pb.left) : null, popParent: p ? (p.parentElement.tagName + '.' + p.parentElement.className.split(' ')[0]) : null, pos: p ? getComputedStyle(p).position : null, transform: p ? getComputedStyle(p).transform : null }
}, label)

const hover = async () => {
  const box = await page.evaluate(() => { const td = document.querySelectorAll('.el-table__body tbody tr.el-table__row')[0].querySelectorAll('td')[3]; const b = td.getBoundingClientRect(); return { x: b.left + 40, y: b.top + b.height / 2 } })
  await page.mouse.move(box.x, box.y)
  await page.waitForTimeout(400)
}
const unhover = async () => { await page.mouse.move(5, 400); await page.waitForTimeout(300) }

await hover(); console.log(JSON.stringify(await read('baseline(backdrop-filter on)')))
await unhover()
await page.addStyleTag({ content: '.app-container { backdrop-filter: none !important; -webkit-backdrop-filter: none !important; }' })
await page.waitForTimeout(200)
await hover(); console.log(JSON.stringify(await read('backdrop-filter off')))
await browser.close()
