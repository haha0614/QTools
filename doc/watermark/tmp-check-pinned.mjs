
import { chromium } from 'playwright-core';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] });
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } });
const p = await ctx.newPage();
const errs = [];
p.on('console', (m) => { if (m.type() === 'error') errs.push(m.text().slice(0,120)); });
await p.goto('http://localhost/tool/mrds', { waitUntil: 'domcontentloaded', timeout: 45000 });
await p.waitForTimeout(6000);
const info = await p.evaluate(() => {
  const cards = [...document.querySelectorAll('.mr-pcard')];
  return cards.map((c) => { const img = c.querySelector('img'); return { t: (c.innerText||'').replace(/\s+/g,' ').slice(0,26), src: img?img.getAttribute('src'):null, nw: img?img.naturalWidth:-1 }; });
});
console.log(JSON.stringify(info));
const box = await p.evaluate(() => { const s = document.querySelector('.mr-pinned'); if (!s) return null; const r = s.getBoundingClientRect(); return { x: r.x, y: r.y, w: r.width, h: r.height, top: Math.max(0, r.y + window.scrollY - 60) }; });
if (box) { await p.evaluate((y) => window.scrollTo(0, y), box.top); await p.waitForTimeout(900); }
await p.screenshot({ path: 'E:/111/project/QTools/tmp/mrds-pinned-3.png', fullPage: false });
console.log('console errors', errs.length, errs.slice(0,3).join(' | '));
await b.close();
