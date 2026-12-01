import { chromium } from 'playwright-core';
const BASE = process.env.BASE;
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio'] });
const ctx = await b.newContext({ viewport: { width: 1360, height: 1100 } });
const p = await ctx.newPage();
await p.goto(BASE + '/category/mrds/', { waitUntil: 'domcontentloaded', timeout: 45000 });
await p.waitForTimeout(2500);
const info = await p.evaluate(() => {
  const out = [];
  for (const a of document.querySelectorAll('a[href*="/archives/"]')) {
    const m = (a.getAttribute('href') || '').match(/archives\/(\d+)/);
    if (!m) continue;
    const r = a.getBoundingClientRect();
    out.push({ id: m[1], x: Math.round(r.left), y: Math.round(r.top), w: Math.round(r.width), h: Math.round(r.height) });
  }
  return out.slice(0, 10);
});
console.log(JSON.stringify(info));
await p.screenshot({ path: 'E:/111/project/QTools/tmp/source-cat-top.png', clip: { x: 0, y: 0, width: 1360, height: 1100 } });
await b.close();
