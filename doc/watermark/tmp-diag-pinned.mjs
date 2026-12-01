import { chromium } from 'playwright-core';
import { sql } from '../lib/db.mjs';
const BASE = process.env.BASE;
const exe = 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const b = await chromium.launch({ executablePath: exe, headless: true, args: ['--mute-audio'] });
const ctx = await b.newContext({ viewport: { width: 1300, height: 950 } });
const p = await ctx.newPage();
await p.goto(BASE + '/category/mrds/', { waitUntil: 'domcontentloaded', timeout: 45000 });
await p.waitForTimeout(2200);
for (let i = 0; i < 4; i++) { await p.mouse.wheel(0, 2000); await p.waitForTimeout(300); }
const list = await p.evaluate(() => {
  const out = []; const seen = new Set();
  for (const a of document.querySelectorAll('a[href*="/archives/"]')) {
    const m = (a.getAttribute('href') || '').match(/archives\/(\d+)/);
    if (!m || seen.has(m[1])) continue; seen.add(m[1]);
    const card = a.closest('article, .post-card, .brick, .archives, li, div') || a;
    const txt = (a.getAttribute('title') || a.textContent || card.innerText || '').replace(/\s+/g, ' ').trim();
    out.push({ id: m[1], t: txt.slice(0, 34), img: !!card.querySelector('img,[style*="background-image"]') });
  }
  return out;
});
await b.close();
const noCover = new Set(sql("select source_id from tool_web_post where cover is null or cover='';").split('\n').map((s) => s.trim()).filter(Boolean));
console.log('total', list.length);
list.slice(0, 10).forEach((e) => console.log(e.id, e.img ? 'img' : 'noimg', noCover.has(e.id) ? 'DB-noCover' : 'db-ok', e.t));
console.log('--- featured now ---');
console.log(sql('select source_id, featured_kind, featured from tool_web_post where featured=1 order by featured_kind limit 30'));
