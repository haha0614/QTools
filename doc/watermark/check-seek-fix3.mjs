import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const p = await b.newPage({ viewport: { width: 1280, height: 800 } })
const streams = []
p.on('request', (r) => { const m = r.url().match(/[?&]t=([\d.]+)/); if (m) streams.push(+m[1]) })
p.on('console', (m) => { if (m.type() === 'error') console.log('ERR', m.text().slice(0,120)) })
await p.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'load' })
await p.waitForTimeout(2500)
const box = await p.$eval('.qtp-scrub', (el) => { const r = el.getBoundingClientRect(); return { x: r.x, y: r.y, w: r.width, h: r.height } })
const st = () => p.evaluate(() => {
  const v = document.querySelector('.qtp video'), t = document.querySelector('.qtp-time')
  return { srcT: (v.src.match(/t=([\d.]+)/)||[])[1] || null, cur: +v.currentTime.toFixed(2), dur: +v.duration.toFixed(2), paused: v.paused, time: t.textContent.trim() }
})
await p.evaluate(() => document.querySelector('.qtp video').play().catch(() => {}))
await p.waitForTimeout(800)
await p.mouse.click(box.x + box.w * 0.85, box.y + box.h / 2)
await p.waitForTimeout(1200)
console.log('ORIG-SEEK', JSON.stringify(await st()), 'streams', JSON.stringify(streams))
await p.selectOption('.qtp-qsel', { value: '720' })
await p.waitForTimeout(2200)
console.log('Q720', JSON.stringify(await st()))
await p.mouse.move(box.x + box.w * 0.4, box.y + box.h / 2)
await p.waitForTimeout(1200)
const pv = await p.evaluate(() => {
  const card = document.querySelector('.qtp-sprite-card'), clip = card && card.querySelector('video.qtp-sprite-clip')
  return card ? { clip: !!clip, cur: clip ? +clip.currentTime.toFixed(2) : null, dur: clip ? +clip.duration.toFixed(2) : null, label: (card.querySelector('.qtp-sprite-time')||{}).textContent, playing: clip ? !clip.paused : null } : null
})
console.log('PREVIEW@40%', JSON.stringify(pv))
await p.screenshot({ path: 'E:/111/project/QTools/tmp/seek-720-fixed.png' })
await b.close()
