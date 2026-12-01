import { chromium } from 'playwright-core'
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] })
const page = await b.newPage({ viewport: { width: 1280, height: 800 } })
const posts = []
page.on('request', r => { if (r.url().includes('/api/media/user') && r.method() === 'POST') { try { const d = JSON.parse(r.postData()); posts.push({ pos: d.recent && d.recent.pos, at: Date.now() }) } catch (e) { posts.push({ raw: (r.postData()||'').slice(0, 60) }) } } })
await page.goto('http://localhost/media#play=c11b1aed039e', { waitUntil: 'networkidle' })
await page.waitForSelector('.qtp-scrub-main', { timeout: 20000 })
await page.waitForTimeout(1200)
const mark = posts.length
await page.evaluate(() => document.querySelector('video').play())
await page.waitForTimeout(12000)
console.log('play12s posts', posts.length - mark, JSON.stringify(posts.slice(mark)))
const m2 = posts.length
await page.evaluate(() => document.querySelector('video').pause())
await page.waitForTimeout(6000)
console.log('paused6s new posts', posts.length - m2, JSON.stringify(posts.slice(m2)))
const m3 = posts.length
await page.evaluate(() => { const v = document.querySelector('video'); v.currentTime = 93 })
await page.waitForTimeout(6500)
console.log('nearend posts', posts.length - m3, JSON.stringify(posts.slice(m3)))
const resume = await page.evaluate(() => Object.fromEntries(Object.keys(localStorage).map(k => [k, String(localStorage.getItem(k)).slice(0, 40)])))
console.log('storage', JSON.stringify(resume))
await b.close()
