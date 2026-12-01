import { chromium } from 'playwright-core';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: false, args: ['--mute-audio','--window-position=-32000,-32000'] });
const ctx = await b.newContext({ viewport: { width: 1890, height: 922 } });
const p = await ctx.newPage();
const id = process.argv[2];
await p.goto('http://localhost/tool/mrds?focus=' + id, { waitUntil: 'domcontentloaded', timeout: 60000 });
await p.waitForTimeout(3000);
await p.evaluate((pid) => document.querySelector('[data-post-id="' + pid + '"]').click(), id);
const seen = [];
for (let i = 0; i < 90; i += 1) {
  const s = await p.evaluate(() => {
    const c = document.querySelector('.qtp-cover');
    const v = document.querySelector('.qtp-video');
    return { c: c ? Number(getComputedStyle(c).opacity) : -1, r: v ? v.readyState : -1 };
  });
  seen.push(s);
  if (s.c === 0) break;
  await p.waitForTimeout(150);
}
const uniq = [];
for (const s of seen) { const k = s.c + '/' + s.r; if (uniq[uniq.length - 1] !== k) uniq.push(k); }
console.log('变化序列:', uniq.join(' → '));
console.log('是否出现淡出中间值:', seen.some((s) => s.c > 0 && s.c < 1) ? '是 ✓' : '未采到');
await b.close();