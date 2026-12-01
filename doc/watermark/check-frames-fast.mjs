import { chromium } from 'playwright-core';
import crypto from 'node:crypto';
import fs from 'node:fs';
const OUT = 'E:/111/project/QTools/doc/shots/frames2';
fs.mkdirSync(OUT, { recursive: true });
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: false, args: ['--mute-audio','--window-position=-32000,-32000'] });
const ctx = await b.newContext({ viewport: { width: 1890, height: 922 } });
const p = await ctx.newPage();
await p.goto('http://localhost/tool/mrds?focus=152146', { waitUntil: 'networkidle', timeout: 60000 });
await p.waitForTimeout(2000);
await p.evaluate(() => document.querySelector('[data-post-id="152146"]').click());
let clip = null;
for (let i = 0; i < 40 && !clip; i += 1) {
  const r = await p.evaluate(() => {
    const el = document.querySelector('.md-player-box');
    if (!el) return null;
    const b = el.getBoundingClientRect();
    return { x: Math.round(b.x), y: Math.round(b.y), width: Math.round(b.width), height: Math.round(b.height) };
  });
  if (r && r.width > 50) clip = r;
  else await p.waitForTimeout(30);
}
const seq = [];
const t0 = Date.now();
for (let i = 0; i < 26; i += 1) {
  const buf = await p.screenshot({ clip, type: 'jpeg', quality: 40 });
  const h = crypto.createHash('md5').update(buf).digest('hex').slice(0, 6);
  const st = await p.evaluate(() => {
    const c = document.querySelector('.qtp-cover');
    const v = document.querySelector('.qtp-video');
    const g = document.querySelector('.mr-grow');
    return { c: c ? Number(getComputedStyle(c).opacity).toFixed(2) : 'x', rs: v ? v.readyState : -1, grow: g ? '1' : '0' };
  });
  const tag = h + ' c' + st.c + ' rs' + st.rs + ' grow' + st.grow;
  if (!seq.length || seq[seq.length - 1].tag.split(' ')[0] !== h) { seq.push({ at: Date.now() - t0, tag, buf }); }
  await p.waitForTimeout(120);
}
console.log('不同画面数:', seq.length);
seq.forEach((s, i) => { fs.writeFileSync(OUT + '/' + i + '.jpg', s.buf); console.log('  #' + i, s.at + 'ms', s.tag); });
await b.close();