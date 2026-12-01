import { chromium } from 'playwright-core';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: false, args: ['--mute-audio','--window-position=-32000,-32000'] });
const ctx = await b.newContext({ viewport: { width: 1890, height: 922 } });
const p = await ctx.newPage();
const id = process.argv[2];
await p.goto('http://localhost/tool/mrds?focus=' + id, { waitUntil: 'domcontentloaded', timeout: 60000 });
await p.waitForTimeout(3000);
const probe = async (label) => {
  const r = await p.evaluate(() => {
    const box = document.querySelector('.md-player-box');
    if (!box) return { box: null, imgs: [] };
    const bb = box.getBoundingClientRect();
    const el = document.elementFromPoint(bb.left + bb.width / 2, bb.top + bb.height / 2);
    const imgs = [...document.querySelectorAll('img')].map((i) => ({ src: (i.currentSrc || i.src || '').slice(-30), cls: i.className, op: getComputedStyle(i).opacity, vis: i.getBoundingClientRect().width > 0 })).filter((x) => x.vis);
    return { box: Math.round(bb.width) + 'x' + Math.round(bb.height), top: el ? el.className || el.tagName : null, imgs };
  });
  console.log(label, JSON.stringify(r));
};
await p.evaluate((pid) => document.querySelector('[data-post-id="' + pid + '"]').click(), id);
await p.waitForTimeout(60);
await probe('60ms');
await p.waitForTimeout(400);
await probe('460ms');
await p.waitForTimeout(1500);
await probe('2s');
await b.close();