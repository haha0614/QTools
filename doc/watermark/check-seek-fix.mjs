import { chromium } from 'playwright-core'

const exe = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
const b = await chromium.launch({ executablePath: exe, headless: true, args: ['--mute-audio','--no-sandbox','--window-size=1280,800'] })
const p = await b.newPage({ viewport: { width: 1280, height: 800 } })
const streams = []
p.on('request', (r) => { const u = r.url(); if (/\/media\/(stream|file)\?/.test(u)) streams.push(u.replace('http://localhost','').slice(0,120)) })
p.on('console', (m) => { if (m.type() === 'error') console.log('CONSOLE-ERR', m.text().slice(0,140)) })

await p.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'load' })
await p.waitForTimeout(3500)
const dump = async (tag) => {
  const d = await p.evaluate(() => {
    const v = document.querySelector('.qtp video')
    const t = document.querySelector('.qtp-time')
    const sel = document.querySelector('.qtp-qsel')
    return { src: v && v.src.slice(-70), cur: v && +v.currentTime.toFixed(2), dur: v && +v.duration.toFixed(2), paused: v && v.paused, seekable: v && v.seekable.length ? +v.seekable.end(0).toFixed(1) : -1, time: t && t.textContent.trim(), q: sel && sel.value, ls: Object.keys(localStorage).filter(k=>/pos|quality|qual/i.test(k)).slice(0,6) }
  })
  console.log(tag, JSON.stringify(d))
  return d
}
await dump('OPEN')
if (await p.$('.qtp-qsel')) {
  await p.selectOption('.qtp-qsel', { value: '720' }).catch(async () => { await p.$eval('.qtp-qsel', (el) => { el.value = '720'; el.dispatchEvent(new Event('change', { bubbles: true })) }) })
  await p.waitForTimeout(2500)
  await dump('Q720')
}
const box = await p.$eval('.qtp-scrub', (el) => { const r = el.getBoundingClientRect(); return { x: r.x, y: r.y, w: r.width, h: r.height } })
await p.mouse.click(box.x + box.w * 0.85, box.y + box.h / 2)
await p.waitForTimeout(1200); await dump('SEEK85+1s')
await p.waitForTimeout(2500); await dump('SEEK85+3.7s')
console.log('STREAMS', JSON.stringify(streams.slice(-6), null, 0))
await b.close()
