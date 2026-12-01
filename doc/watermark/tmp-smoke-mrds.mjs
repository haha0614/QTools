
import { chromium } from 'playwright-core';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] });
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } });
const p = await ctx.newPage();
const errs = [];
p.on('console', (m) => { if (m.type() === 'error') errs.push(m.text().slice(0, 140)); });
const out = {};
await p.goto('http://localhost/tool/mrds', { waitUntil: 'domcontentloaded', timeout: 45000 });
await p.waitForTimeout(6000);

out.cards = await p.locator('.mr-card').count();
out.broken = await p.evaluate(() => [...document.querySelectorAll('.mr-card img')].filter(i => i.complete && i.naturalWidth === 0).length);
out.pinned = await p.locator('.mr-pcard').count();
out.featuredStrip = await p.evaluate(() => document.querySelectorAll('.mr-featured .mr-fcard, .mr-featured-x .mr-fcard').length);

// 分类筛选
try {
  const chip = p.locator('.mr-cats button, .mr-cat').filter({ hasText: '必撸大赛' }).first();
  await chip.click({ timeout: 5000 });
  await p.waitForTimeout(3500);
  out.filterCards = await p.locator('.mr-card').count();
  out.pinnedHidden = await p.locator('.mr-pcard').count();
  const all = p.locator('.mr-cats button, .mr-cat').filter({ hasText: '全部' }).first();
  await all.click({ timeout: 5000 });
  await p.waitForTimeout(3000);
} catch (e) { out.filterErr = String(e.message).slice(0, 80); }

// 搜索
try {
  const inp = p.locator('input.mr-search').first();
  await inp.click({ timeout: 5000 });
  await inp.fill('心梗');
  await inp.press('Enter');
  await p.waitForTimeout(4000);
  out.searchCards = await p.locator('.mr-card').count();
  await inp.fill('');
  await inp.press('Enter');
  await p.waitForTimeout(3000);
} catch (e) { out.searchErr = String(e.message).slice(0, 80); }

// 打开详情
try {
  await p.locator('.mr-card').first().click({ timeout: 5000 });
  await p.waitForTimeout(5000);
  out.detailOpen = await p.locator('.mr-detail, .mr-detail-wrap, [class*=mr-detail]').count();
  out.detailVideos = await p.locator('video').count();
  out.detailTitle = (await p.locator('[class*=mr-detail] h2, [class*=mr-detail] h1').first().innerText().catch(() => '')).slice(0, 30);
} catch (e) { out.detailErr = String(e.message).slice(0, 80); }

out.consoleErrors = errs.length;
console.log(JSON.stringify(out, null, 1));
await b.close();
