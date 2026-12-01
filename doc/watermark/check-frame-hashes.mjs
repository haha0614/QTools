import { chromium } from 'playwright-core';
import crypto from 'node:crypto';
import fs from 'node:fs';
const OUT = 'E:/111/project/QTools/doc/shots/frames';
fs.mkdirSync(OUT, { recursive: true });
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: false, args: ['--mute-audio','--window-position=-32000,-32000'] });
const ctx = await b.newContext({ viewport: { width: 1890, height: 922 } });
const p = await ctx.newPage();
const net = [];
p.on('response', async (r) => {
  const u = r.url();
  if (u.includes('/playlist.m3u8') || u.includes('/hls/')) net.push(r.status() + ' ' + u.slice(u.indexOf('/api/'), u.indexOf('/api/') + 60));
});
await p.goto('http://localhost/tool/mrds?focus=152146', { waitUntil: 'networkidle', timeout: 60000 });
await p.waitForTimeout(2500);
await p.evaluate(() => document.querySelector('[data-post-id="152146"]').click());
const seen = [];
const t0 = Date.now();
for (let i = 0; i < 45; i += 1) {
  const el = await p.$('.md-player-box');
  if (el) {
    const buf = await el.screenshot({ type: 'png' });
    const h = crypto.createHash('md5').update(buf).digest('hex').slice(0, 8);
    const st = await p.evaluate(() => {
      const c = document.querySelector('.qtp-cover');
      const v = document.querySelector('.qtp-video');
      const hint = document.querySelector('.qtp-hint');
      return { cover: c ? Number(getComputedStyle(c).opacity).toFixed(2) : 'x', rs: v ? v.readyState : -1, ct: v ? Number(v.currentTime).toFixed(2) : '', hint: hint ? hint.textContent.slice(0, 18) : '', vw: v ? v.videoWidth : 0 };
    });
    const tag = h + '|' + st.cover + '|rs' + st.rs + '|ct' + st.ct + '|' + st.vw + '|' + st.hint;
    if (!seen.length || seen[seen.length - 1].tag !== tag) {
      fs.writeFileSync(OUT + '/' + i + '_' + h + '.png', buf);
      seen.push({ at: Date.now() - t0, tag, h });
    }
  }
  await p.waitForTimeout(150);
}
console.log('画面变化序列:');
for (const s of seen) console.log(' ', s.at + 'ms', s.tag);
console.log('网络:', net.slice(0, 8).join(' | '));
await b.close();