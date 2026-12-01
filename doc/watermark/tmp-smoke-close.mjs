
import { chromium } from 'playwright-core';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio','--no-sandbox'] });
const ctx = await b.newContext({ viewport: { width: 1440, height: 900 } });
const p = await ctx.newPage();
const out = {};
await p.goto('http://localhost/tool/mrds', { waitUntil: 'domcontentloaded', timeout: 45000 });
await p.waitForTimeout(6000);
await p.locator('.mr-card').first().click({ timeout: 6000 });
await p.waitForTimeout(5000);
out.openState = await p.evaluate(() => ({ hist: !!(window.history.state && window.history.state.mrdsSheet), mask: document.querySelectorAll('.mr-mask').length }));
out.closeBtnDisplay = await p.locator('.mr-sheet-close').first().evaluate((el) => getComputedStyle(el).display).catch((e) => 'err:' + e.message.slice(0, 40));
// 点文字「关闭」
await p.locator('.mr-sheet button', { hasText: '关闭' }).first().click({ timeout: 6000 });
await p.waitForTimeout(300);
out.after300 = await p.locator('.mr-mask').count();
await p.waitForTimeout(1200);
out.after1500 = await p.locator('.mr-mask').count();
out.histAfter = await p.evaluate(() => !!(window.history.state && window.history.state.mrdsSheet));
// 再开再关一次：用遮罩空白区点
await p.locator('.mr-card').nth(1).click({ timeout: 6000 });
await p.waitForTimeout(4000);
out.reopen = await p.locator('.mr-mask').count();
await p.mouse.click(40, 450);
await p.waitForTimeout(1200);
out.afterMaskClick = await p.locator('.mr-mask').count();
console.log(JSON.stringify(out, null, 1));
await b.close();
