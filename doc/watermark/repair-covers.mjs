import fs from 'node:fs';
import path from 'node:path';
import { fetchText, parseCards, mapLimit, downloadCover, sniffImage } from './lib/collect.mjs';
import { UA } from './lib/collect.mjs';

/**
 * 修补"不是图片"的封面。
 *
 * 背景：2026-12-12 的灰卡事故——crawl-feeds.mjs 直接把 CDN 的 AES 密文落盘，
 * 前端 <img> 解不开就退化成分类占位文字。downloadCover 现在会解密+魔数校验，
 * 这个脚本负责把历史上已经写坏的 cover.jpg 重取一遍。
 *
 * 用法：
 *   node repair-covers.mjs            # 只修坏的
 *   node repair-covers.mjs 206085 ...  # 只修指定 id
 *   DRY=1 node repair-covers.mjs      # 只报告
 */

const HERE = path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1'));
const WEBROOT = process.env.QTOOLS_WEBROOT || path.resolve(HERE, '../../../data/media/web');
const BASE = process.env.BASE || 'https://able.nwfuhxhj.cc';
const PAGES = Number(process.env.PAGES || 3);
const DRY = process.env.DRY === '1';

const args = process.argv.slice(2).filter((a) => /^\d+$/.test(a));

function badCovers() {
  const out = [];
  for (const id of fs.readdirSync(WEBROOT).filter((d) => /^\d+$/.test(d))) {
    const f = path.join(WEBROOT, id, 'cover.jpg');
    let buf;
    try { buf = fs.readFileSync(f); } catch { continue; }
    if (!sniffImage(buf)) out.push(id);
  }
  return out;
}

const targets = args.length ? args : badCovers();
console.log('待修封面', targets.length, targets.slice(0, 20).join(',') || '-');
if (!targets.length || DRY) process.exit(0);

// 封面 URL 只在列表/分类卡片里（详情页没有 loadBannerDirect），按 id 反查
const want = new Set(targets);
const home = await fetchText(BASE + '/');
const feeds = [{ name: '首页', url: BASE + '/' }];
for (const m of home.matchAll(/<a[^>]+href="([^"]*\/category\/[^"]*)"[^>]*>([\s\S]*?)<\/a>/g)) {
  const name = m[2].replace(/<[^>]*>/g, '').replace(/\s+/g, ' ').trim();
  if (!name || name.length > 8) continue;
  const url = m[1].startsWith('http') ? m[1] : BASE + m[1];
  if (!feeds.some((f) => f.url === url)) feeds.push({ name, url });
}

const found = new Map();
await mapLimit(feeds, 4, async (f) => {
  for (let page = 1; page <= PAGES && found.size < want.size; page++) {
    const url = page === 1 ? f.url : f.url.replace(/\/$/, '') + '/page/' + page + '/';
    let cards;
    try { cards = parseCards(await fetchText(url)); } catch (e) { console.log('  ', f.name, 'p' + page, 'fail', String(e.message).slice(0, 60)); break; }
    for (const c of cards) if (want.has(c.id) && c.coverUrl && !found.has(c.id)) found.set(c.id, c.coverUrl);
  }
});

let ok = 0;
const failed = [];
await mapLimit(targets, 3, async (id) => {
  const url = found.get(id);
  if (!url) { failed.push(id + ':无封面URL'); return; }
  try {
    const out = await downloadCover(url, path.join(WEBROOT, id, 'cover.jpg'));
    if (out.written) { ok += 1; console.log('  fixed', id, out.format, out.bytes); }
    else failed.push(id + ':太小');
  } catch (e) {
    failed.push(id + ':' + String(e.message).slice(0, 40));
  }
});
console.log('修好', ok, '/', targets.length, '| 失败', failed.join(',') || '-');
process.exit(0);
