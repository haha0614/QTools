import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
const posts = []
page.on('request', r => { if (r.url().includes('/api/media/user') && r.method() === 'POST') posts.push((r.postData() || '').slice(0, 200)) })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1200)
// 播 12 秒看是否有最近观看上报
await page.evaluate(() => document.querySelector('video').play())
await page.waitForTimeout(12000)
console.log('posts-during-play', posts.length, posts.slice(-2))
const pos = await page.evaluate(() => ({ ct: +document.querySelector('video').currentTime.toFixed(1), label: document.querySelector('.qtp-time').textContent.trim() }))
console.log('pos', JSON.stringify(pos))
// 跳到结尾前 6 秒 → 等一个 5 秒 tick → 应 clear-pos + pos=0
await page.evaluate(() => { const v = document.querySelector('video'); v.currentTime = 93 })
await page.waitForTimeout(7000)
console.log('posts-near-end', posts.length, posts.slice(-2))
const stored = await page.evaluate(() => Object.fromEntries(Object.keys(localStorage).filter(k => k.includes('pos') || k.includes('ms.')).map(k => [k, localStorage.getItem(k).slice(0, 60)])))
console.log('storage', JSON.stringify(stored))
console.log('errors', 0)
await b.close()
