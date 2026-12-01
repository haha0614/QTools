import { chromium } from 'playwright-core'

const ID = 'c11b1aed039e'
const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio', '--no-sandbox'] })
const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
const frames = []
page.on('request', (r) => { const u = r.url(); if (u.includes('/api/media/frame/')) frames.push(u) })
const errs = []
page.on('console', (m) => { if (m.type() === 'error') errs.push(m.text()) })
await page.goto('http://localhost/media#play=' + ID, { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1200)

const bar = await page.$('.qtp-scrub-main')
const bb = await bar.boundingBox()
const y = bb.y + bb.height / 2
const dur = await page.evaluate(() => { const t = document.querySelector('.qtp-time')?.textContent || ''; const m = t.match(/\/\s*(\d+):(\d+)/); return m ? (+m[1]) * 60 + (+m[2]) : 0 })
console.log('bar', Math.round(bb.x), Math.round(bb.y), Math.round(bb.width), 'x', Math.round(bb.height), 'dur', dur)

async function snap(tag) {
  return await page.evaluate(() => {
    const card = document.querySelector('.qtp-sprite-card')
    const img = document.querySelector('.qtp-sprite-frame')
    const clip = document.querySelector('.qtp-sprite-clip')
    return {
      card: card ? card.getBoundingClientRect().width + 'x' + card.getBoundingClientRect().height : null,
      frame: img ? img.getAttribute('src') : '',
      frameNatural: img ? img.naturalWidth + 'x' + img.naturalHeight : '',
      clip: clip ? Number(clip.currentTime).toFixed(2) : null,
      label: document.querySelector('.qtp-sprite-time')?.textContent || ''
    }
  })
}

// 1) 悬停 50%：立刻采样（应无精确帧）+ 400ms 后（应有）
await page.mouse.move(bb.x + bb.width * 0.5, y)
await page.waitForTimeout(60)
console.log('t+60ms   ', JSON.stringify(await snap()))
await page.waitForTimeout(500)
console.log('t+560ms  ', JSON.stringify(await snap()))

// 2) 悬停 90%
await page.mouse.move(bb.x + bb.width * 0.9, y)
await page.waitForTimeout(600)
console.log('90%      ', JSON.stringify(await snap()))

// 3) 横扫一遍：20 步快速移动，停在 20%
const before = frames.length
for (let i = 0; i <= 20; i++) { await page.mouse.move(bb.x + bb.width * (0.9 - 0.7 * i / 20), y); await page.waitForTimeout(25) }
await page.waitForTimeout(700)
console.log('sweep requests:', frames.length - before, '| last', JSON.stringify(await snap()))

// 4) 离开
await page.mouse.move(640, 200)
await page.waitForTimeout(300)
console.log('leave    ', JSON.stringify(await snap()))
console.log('total frame requests', frames.length, frames.slice(-3))
console.log('console errors', errs.length, errs.slice(0, 3))
await page.screenshot({ path: 'E:/111/project/QTools/tmp/frame-hover.png' })
await browser.close()
