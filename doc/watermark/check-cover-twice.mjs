import { chromium } from 'playwright-core';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: false, args: ['--mute-audio','--window-position=-32000,-32000'] });
const ctx = await b.newContext({ viewport: { width: 1890, height: 922 } });
const p = await ctx.newPage();
await p.goto('http://localhost/tool/mrds?focus=152146', { waitUntil: 'networkidle', timeout: 60000 });
await p.waitForTimeout(2500);
// 连开两次，确认封面不再被换掉
for (let round = 1; round <= 2; round += 1) {
  await p.evaluate(() => document.querySelector('[data-post-id="152146"]').click());
  const seen = new Set();
  for (let i = 0; i < 40; i += 1) {
    const s = await p.evaluate(() => {
      const c = document.querySelector('.qtp-cover');
      return c ? (c.getAttribute('src') || '') : '';
    });
    if (s) seen.add(s);
    await p.waitForTimeout(120);
  }
  const cardSrc = await p.evaluate(() => { const c = document.querySelector('[data-post-id="152146"] img'); return c ? c.getAttribute('src') : null; });
  console.log('第' + round + '次打开 → 播放器封面出现过:', [...seen].join(' , '), '| 卡片封面:', cardSrc);
  await p.keyboard.press('Escape');
  await p.waitForTimeout(800);
}
await b.close();