
import { chromium } from 'playwright-core';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] });
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } });
const p = await ctx.newPage();
const errs = [];
p.on('console', (m) => { if (m.type() === 'error') errs.push(m.text().slice(0, 200)); });
const out = {};
await p.goto('http://localhost/tool/mrds', { waitUntil: 'domcontentloaded', timeout: 45000 });
await p.waitForTimeout(6000);
out.gridErrors = errs.slice();
await p.locator('.mr-card').first().click({ timeout: 6000 });
await p.waitForTimeout(6000);
out.sheet = await p.locator('.mr-sheet').count();
out.sheetVisible = await p.locator('.mr-sheet').first().isVisible().catch(() => false);
out.videos = await p.locator('.mr-sheet video').count();
out.segments = (await p.locator('.mr-sheet').first().innerText().catch(() => '')).match(/第 \d+ 段/g) || [];
out.imgs = await p.locator('.mr-sheet img').count();
// 播放第一段
try {
  const v = p.locator('.mr-sheet video').first();
  await v.click({ timeout: 4000 });
  await p.waitForTimeout(3000);
  out.playState = await v.evaluate((el) => ({ t: Math.round(el.currentTime * 10) / 10, paused: el.paused, dur: Math.round(el.duration * 10) / 10, src: (el.currentSrc || '').slice(-60) }));
} catch (e) { out.playErr = String(e.message).slice(0, 80); }
// 关闭
await p.locator('.mr-sheet-close').click({ timeout: 5000 }).catch(() => {});
await p.waitForTimeout(1500);
out.sheetAfterClose = await p.locator('.mr-sheet').count();
// 下载记录
try { await p.locator('text=下载记录').first().click({ timeout: 5000 }); await p.waitForTimeout(2500); out.dlDialog = await p.locator('.el-dialog').filter({ hasText: '下载记录' }).count(); } catch (e) { out.dlErr = String(e.message).slice(0, 60); }
out.consoleErrors = errs.length;
out.errs = errs.slice(0, 4);
console.log(JSON.stringify(out, null, 1));
await b.close();
