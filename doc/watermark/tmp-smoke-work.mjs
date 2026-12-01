
import { chromium } from 'playwright-core';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] });
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } });
const p = await ctx.newPage();
const errs = [];
p.on('console', (m) => { if (m.type() === 'error') errs.push(m.text().slice(0, 140)); });
const out = {};
await p.goto('http://localhost/media', { waitUntil: 'domcontentloaded', timeout: 45000 });
await p.waitForTimeout(7000);
out.title = await p.title();
out.links = await p.locator('a').count();
out.text = (await p.evaluate(() => document.body.innerText.slice(0, 300))).replace(/\s+/g, ' ');
// 找 Mira 这条
const hit = p.getByText('推特台湾摄影师 EdMosaic', { exact: false }).first();
out.found = await hit.count();
if (out.found) {
  await hit.click({ timeout: 8000 });
  await p.waitForTimeout(5000);
  out.url = p.url();
  out.workSec = await p.locator('[data-vp-sec="work"]').count();
  out.workParas = await p.locator('.vp-work-p').count();
  out.workImgs = await p.locator('.vp-work-img').count();
  out.workHead = (await p.locator('[data-vp-sec="work"]').first().innerText().catch(() => '')).slice(0, 220).replace(/\s+/g, ' ');
  out.video = await p.evaluate(() => { const v = document.querySelector('video'); return v ? { src: (v.currentSrc||v.src||'').slice(0,60), dur: Math.round(v.duration||0) } : null; });
  await p.screenshot({ path: 'E:/111/project/QTools/tmp/media-work-panel.png' });
}
out.errs = errs.slice(0, 6);
console.log(JSON.stringify(out, null, 1));
await b.close();
