import { chromium } from 'playwright-core';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: false, args: ['--mute-audio','--window-position=-32000,-32000'] });
const ctx = await b.newContext({ viewport: { width: 1890, height: 922 } });
const p = await ctx.newPage();
const id = process.argv[2];
await p.goto('http://localhost/tool/mrds?focus=' + id, { waitUntil: 'domcontentloaded', timeout: 60000 });
await p.waitForTimeout(3000);
await p.evaluate((pid) => document.querySelector('[data-post-id="' + pid + '"]').click(), id);
const rows = [];
for (let i = 0; i < 40; i += 1) {
  const s = await p.evaluate(() => {
    const box = document.querySelector('.md-player-box');
    const c = document.querySelector('.qtp-cover');
    const v = document.querySelector('.qtp-video');
    if (!box || !v) return null;
    const r = box.getBoundingClientRect();
    return {
      t: Math.round(r.width) + 'x' + Math.round(r.height),
      cover: c ? Number(getComputedStyle(c).opacity).toFixed(2) : 'none',
      rs: v.readyState, ct: Number(v.currentTime || 0).toFixed(2),
      vw: v.videoWidth, vh: v.videoHeight,
      coverSrc: c ? (c.getAttribute('src') || '').slice(-22) : ''
    };
  });
  if (s) rows.push(s);
  await p.waitForTimeout(200);
}
let last = '';
for (const r of rows) {
  const k = JSON.stringify(r);
  if (k !== last) { console.log(k); last = k; }
}
await b.close();