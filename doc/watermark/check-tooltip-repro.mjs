import { chromium } from 'playwright-core'

const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
page.on('console', m => { if (m.type() === 'error') console.log('CONSOLE-ERR', m.text().slice(0,200)) })
await page.goto('http://localhost:5174/repro.html', { waitUntil: 'load' })
await page.waitForSelector('.el-table__row', { timeout: 30000 })
await page.waitForTimeout(600)

const cell = await page.evaluate(() => {
  const rows = [...document.querySelectorAll('.el-table__body tbody tr.el-table__row')]
  const r = rows[0]
  const tds = [...r.querySelectorAll('td')]
  const td = tds[3]
  const b = td.getBoundingClientRect()
  return { rowTop: r.getBoundingClientRect().top, rowH: r.getBoundingClientRect().height, tdTop: b.top, tdLeft: b.left, tdW: b.width, tdH: b.height, n: rows.length }
})
console.log('CELL', JSON.stringify(cell))

await page.mouse.move(cell.tdLeft + 40, cell.tdTop + (cell.tdH/2))
await page.waitForTimeout(500)
const info = await page.evaluate(() => {
  const pops = [...document.querySelectorAll('.el-popper')].filter(e => e.offsetParent !== null || getComputedStyle(e).display !== 'none')
  return pops.map(p => {
    const b = p.getBoundingClientRect(); const cs = getComputedStyle(p)
    let chain = []; let n = p
    while (n && n.nodeType === 1 && chain.length < 6) { const r = n.getBoundingClientRect(); chain.push(n.tagName.toLowerCase()+'.'+(n.className||'').toString().split(' ').slice(0,2).join('.')+'@'+Math.round(r.top)+','+Math.round(r.left)); n = n.parentElement }
    return { text: p.textContent.slice(0,60), top: Math.round(b.top), left: Math.round(b.left), w: Math.round(b.width), h: Math.round(b.height), pos: cs.position, transform: cs.transform, offsetParent: p.offsetParent ? p.offsetParent.tagName+'.'+p.offsetParent.className.split(' ').slice(0,2).join('.') : null, chain }
  })
})
console.log('POPPERS', JSON.stringify(info, null, 1))
await page.screenshot({ path: 'E:/111/project/QTools/tmp-repro-tooltip.png' })
await browser.close()
