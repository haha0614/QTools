import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const p = await b.newPage({ viewport: { width: 1280, height: 800 } })
p.on('console', (m) => { if (m.type() === 'error') console.log('ERR', m.text().slice(0,120)) })
await p.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'load' })
await p.waitForTimeout(3000)
const box = await p.$eval('.qtp-scrub-main', (el) => { const r = el.getBoundingClientRect(); return { x: r.x, y: r.y, w: r.width, h: r.height } })
console.log('HOST', JSON.stringify(box))
const read = () => p.evaluate(() => {
  const c = document.querySelector('.qtp-sprite-card'), v = document.querySelector('.qtp-sprite-clip')
  return { label: c && c.querySelector('.qtp-sprite-time') ? c.querySelector('.qtp-sprite-time').textContent : null, clipCur: v ? +v.currentTime.toFixed(2) : null, clipDur: v ? +(v.duration || 0).toFixed(2) : null }
})
for (const r of [0.15, 0.33, 0.6, 0.9]) {
  await p.mouse.move(box.x + box.w * r, box.y + box.h / 2)
  await p.waitForTimeout(500)
  const d = await read()
  console.log('RATIO ' + r, JSON.stringify(d), 'expectLabel', Math.round(r * 98.57) + 's')
  const card = await p.$('.qtp-sprite-card')
  if (card && (r === 0.33 || r === 0.9)) await card.screenshot({ path: 'E:/111/project/QTools/tmp/pv-' + String(r).replace('.', '') + '.png' })
}
await b.close()
