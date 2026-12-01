import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const p = await b.newPage({ viewport: { width: 1280, height: 800 } })
const streams = []
p.on('request', (r) => { const u = r.url(); const m = u.match(/[?&]t=([\d.]+)/); if (m) streams.push(+m[1]) })
p.on('console', (m) => { if (m.type() === 'error') console.log('ERR', m.text().slice(0,120)) })
await p.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'load' })
await p.waitForTimeout(2500)
const st = () => p.evaluate(() => {
  const v = document.querySelector('.qtp video'), t = document.querySelector('.qtp-time')
  return { srcT: (v.src.match(/t=([\d.]+)/)||[])[1] || null, cur: +v.currentTime.toFixed(2), elDur: +v.duration.toFixed(2), paused: v.paused, time: t.textContent.trim() }
})
await p.selectOption('.qtp-qsel', { value: '720' })
await p.waitForTimeout(2000)
await p.evaluate(() => { const v = document.querySelector('.qtp video'); return v.play().catch(() => {}) })
await p.waitForTimeout(1500)
console.log('PLAYING', JSON.stringify(await st()))
const box = await p.$eval('.qtp-scrub', (el) => { const r = el.getBoundingClientRect(); return { x: r.x, y: r.y, w: r.width, h: r.height } })
await p.mouse.click(box.x + box.w * 0.85, box.y + box.h / 2)
await p.waitForTimeout(1500)
const a = await st(); console.log('SEEK+1.5s', JSON.stringify(a))
await p.waitForTimeout(2500)
const c = await st(); console.log('SEEK+4s', JSON.stringify(c))
await p.mouse.move(box.x + box.w * 0.4, box.y + box.h / 2)
await p.waitForTimeout(600)
const pv = await p.evaluate(() => {
  const card = document.querySelector('.qtp-sprite-card')
  if (!card) return null
  const clip = card.querySelector('video.qtp-sprite-clip')
  return { hasCard: true, clip: !!clip, clipSrc: clip ? clip.src.replace('http://localhost','').slice(0,60) : null, clipDur: clip ? +clip.duration.toFixed(2) : null, shots: card.querySelectorAll('.qtp-sprite-shot').length, time: (card.querySelector('.qtp-sprite-time')||{}).textContent }
})
console.log('PREVIEW', JSON.stringify(pv))
console.log('STREAM_T', JSON.stringify(streams))
await b.close()
