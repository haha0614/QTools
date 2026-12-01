import { chromium } from 'playwright-core';
const id = process.argv[2] || '154359';
const b = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio'] });
const ctx = await b.newContext({ viewport: { width: 1890, height: 922 } });
const p = await ctx.newPage();
await p.goto('http://localhost/tool/mrds?focus=' + id + '&v=' + Date.now(), { waitUntil: 'domcontentloaded', timeout: 60000 });
await p.waitForTimeout(3200);
const t0 = Date.now();
await p.evaluate((pid) => document.querySelector('[data-post-id="' + pid + '"]').click(), id);
for (let i = 0; i < 14; i += 1) {
  const s = await p.evaluate(() => {
    const g = document.querySelector('.mr-grow');
    const cut = g && g.querySelector('.mr-grow-cut');
    const fit = g && g.querySelector('.mr-grow-fit');
    const r = g ? g.getBoundingClientRect() : null;
    return {
      grow: r ? [Math.round(r.width), Math.round(r.height)] : null,
      xf: g ? (getComputedStyle(g).transform === 'none' ? 'none' : 'matrix') : null,
      cutOp: cut ? Number(getComputedStyle(cut).opacity).toFixed(2) : null,
      fitOp: fit ? Number(getComputedStyle(fit).opacity).toFixed(2) : null
    };
  });
  console.log('t=' + String(Date.now() - t0).padStart(4) + 'ms ' + JSON.stringify(s));
  await p.waitForTimeout(30);
}
await b.close();
