import { chromium } from 'playwright-core';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: false, args: ['--mute-audio','--window-position=-32000,-32000'] });
const ctx = await b.newContext({ viewport: { width: 1890, height: 922 } });
const p = await ctx.newPage();
const id = process.argv[2];
await p.goto('http://localhost/tool/mrds?focus=' + id, { waitUntil: 'domcontentloaded', timeout: 60000 });
await p.waitForTimeout(3000);
await p.evaluate((pid) => document.querySelector('[data-post-id="' + pid + '"]').click(), id);
const out = [];
for (let i = 0; i < 12; i += 1) {
  const s = await p.evaluate(() => {
    const c = document.querySelector('.qtp-cover');
    const v = document.querySelector('.qtp-video');
    return { cover: c ? getComputedStyle(c).opacity : 'none', ready: v ? v.readyState : null };
  });
  out.push(s.cover + '/' + s.ready);
  await p.waitForTimeout(120);
}
console.log('封面透明度/readyState:', out.join(' → '));
await b.close();