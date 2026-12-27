import path from 'node:path';
import { sql } from '../lib/db.mjs';
import { fetchText, parseCards, mapLimit, downloadCover } from './lib/collect.mjs';
import { openBrowser } from './lib/browser-fetch.mjs';

/**
 * 分类页/首页 抓取（纯 HTTP 版）
 *
 * 2026-12-12 起默认走这条路：站点是服务端渲染，实测
 *   /category/<x>/ 35 条 529ms、首页 30 条 2.1s，
 *   条数与浏览器渲染完全一致；而浏览器每页要 goto + 固定等 1.8s + 最多 25 次滚动轮询。
 * 被 Cloudflare 挑战时用 CRAWLER=browser 兜底：无头 Chrome 只负责取回渲染后的 HTML，解析/落库仍走本文件的同一套逻辑
 * （旧 crawl-feeds.browser.mjs 的 DOM 解析已跟不上站点改版，不再接线）。
 *
 * 行为保持与旧实现一致（仅少了两处浪费）：
 *   - 封面只给"库里还没有封面"的行下载（旧实现每轮把 550 张背景图重新解码写盘）
 *   - DB 按页批量写（旧实现每张卡 spawn 一次 mysql，实测 128ms/次）
 */

const HERE = path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1'));
const WEBROOT = process.env.QTOOLS_WEBROOT || path.resolve(HERE, '../../../data/media/web');
const BASE = process.env.BASE || 'https://able.nwfuhxhj.cc';
const PAGES = Number(process.env.PAGES || 3);
const ONLY = process.env.ONLY || '';
const DRY = process.env.DRY === '1';
const CONC = Number(process.env.CRAWL_CONCURRENCY || 4);
const USE_BROWSER = process.env.CRAWLER === 'browser';

const esc = (s) => String(s == null ? '' : s).replace(/\\/g, '\\\\').replace(/'/g, "''");
const t0 = Date.now();

const browser = USE_BROWSER ? await openBrowser() : null;
const getText = (url) => (browser ? browser.text(url) : fetchText(url));
try {
const home = await getText(BASE + '/');
// 分类 feed 从站点导航里取，别写死（源站会加减分类）
const feeds = [{ name: '首页', url: BASE + '/' }];
for (const m of home.matchAll(/<a[^>]+href="([^"]*\/category\/[^"]*)"[^>]*>([\s\S]*?)<\/a>/g)) {
  const name = m[2].replace(/<[^>]*>/g, '').replace(/\s+/g, ' ').trim();
  if (!name || name.length > 8) continue;
  const url = m[1].startsWith('http') ? m[1] : BASE + m[1];
  if (!feeds.some((f) => f.url === url)) feeds.push({ name, url });
}
console.log('feeds', feeds.length, feeds.map((f) => f.name).join(' | '));

const wanted = ONLY ? feeds.filter((f) => f.name.indexOf(ONLY) >= 0) : feeds;
// 浏览器模式只有一个页面对象，必须串行导航
const fetched = await mapLimit(wanted, USE_BROWSER ? 1 : CONC, async (f) => {
  const pagesArr = [];
  for (let page = 1; page <= PAGES; page++) {
    const url = page === 1 ? f.url : f.url.replace(/\/$/, '') + '/page/' + page + '/';
    try {
      pagesArr.push(parseCards(await getText(url)));
    } catch (e) {
      console.log('  ', f.name, 'p' + page, 'fail', String((e && e.message) || e).slice(0, 80));
      break;
    }
  }
  return pagesArr;
});
console.log('fetched', wanted.length, 'feeds in', Date.now() - t0 + 'ms');

const today = (() => { const d = new Date(); return d.getFullYear() * 10000 + (d.getMonth() + 1) * 100 + d.getDate(); })();
const toNum = (s) => {
  const m = (s || '').match(/(?:(\d{4})\s*年\s*)?(\d{1,2})\s*月\s*(\d{1,2})\s*日/);
  if (!m) return 0;
  let n = (m[1] ? Number(m[1]) : new Date().getFullYear()) * 10000 + Number(m[2]) * 100 + Number(m[3]);
  if (!m[1] && n > today + 7) n -= 10000;   // 跨年：1 月看到「12 月 28 日」按去年算
  return n;
};

let rank = Number(sql('select coalesce(max(source_rank),0) from tool_web_post;').trim()) || 0;
const seen = new Set();
const rows = [];                 // 按 feed 顺序落库，保持 source_rank 语义与旧的浏览器实现一致
let homePos = 0;
for (let fi = 0; fi < wanted.length; fi++) {
  const f = wanted[fi];
  for (const cards of fetched[fi]) {
    let fresh = 0;
    for (const c of cards) {
      if (toNum(c.date) === 0) continue;             // 广告位：没有日期，不是帖子
      if (seen.has(c.id)) continue;
      seen.add(c.id);
      rank += 1;
      fresh += 1;
      const isHome = f.name === '首页';
      if (isHome) homePos += 1;
      rows.push({
        id: c.id,
        title: c.title,
        date: c.date,
        category: c.category || '',
        coverUrl: c.coverUrl || '',
        featured: isHome ? 1 : 0,
        homeRank: isHome ? homePos : null,
        rank,
      });
    }
    console.log('  ', f.name, 'cards', cards.length, 'new', fresh);
  }
}

// 既有行的封面：只补缺的，不重写
const existing = new Map();
if (rows.length) {
  const ids = rows.map((r) => "'" + esc(r.id) + "'").join(',');
  for (const line of sql('select source_id, ifnull(cover,\'\') from tool_web_post where source_id in (' + ids + ');').trim().split('\n')) {
    if (!line) continue;
    const [id, cover] = line.split('\t');
    existing.set(id, cover || '');
  }
}
let covers = 0;
const needCover = rows.filter((r) => r.coverUrl && !existing.get(r.id));
await mapLimit(needCover, 3, async (r) => {
  if (DRY) { covers += 1; return; }
  try {
    const out = await downloadCover(r.coverUrl, path.join(WEBROOT, r.id, 'cover.jpg'));
    if (out.written) { r.cover = '/web/' + r.id + '/cover.jpg'; covers += 1; }
  } catch (e) {
    console.log('  cover fail', r.id, String((e && e.message) || e).slice(0, 60));
  }
});

let inserted = 0;
if (!DRY && rows.length) {
  for (let i = 0; i < rows.length; i += 200) {
    const vals = rows.slice(i, i + 200).map((r) => {
      const kind = r.featured ? "'home'" : 'null';
      return "('mrds','" + esc(r.id) + "','" + esc(r.title) + "','" + esc(r.category) + "','" + esc(r.cover || '') + "','"
        + esc(r.date) + "','" + esc(BASE + '/archives/' + r.id + '/') + "'," + r.rank + ',' + r.featured + ',' + kind + ')';
    });
    sql('insert ignore into tool_web_post (source, source_id, title, category, cover, published_at, url, source_rank, featured, featured_kind) values '
      + vals.join(',') + ';');
    inserted += vals.length;
  }
  // 已存在的行 insert ignore 不会更新：首页精选要补 featured / home_rank（语义同旧实现）
  const homes = rows.filter((r) => r.featured);
  if (homes.length) {
    const cases = homes.map((r) => "when '" + esc(r.id) + "' then " + r.homeRank).join(' ');
    const inList = homes.map((r) => "'" + esc(r.id) + "'").join(',');
    sql("update tool_web_post set featured=1, home_rank=case source_id " + cases + ' end, '
      + "featured_kind=case when featured_kind is null or featured_kind='' or featured_kind='home' then 'home' else 'both' end "
      + 'where source_id in (' + inList + ');');
  }
  // 老行原来没封面、这次补到了：把路径写回（不清空已有封面）
  const gotCover = rows.filter((r) => r.cover && !existing.get(r.id));
  if (gotCover.length) {
    const cases = gotCover.map((r) => "when '" + esc(r.id) + "' then '" + esc(r.cover) + "'").join(' ');
    const inList = gotCover.map((r) => "'" + esc(r.id) + "'").join(',');
    sql("update tool_web_post set cover=case source_id " + cases + ' end '
      + "where source_id in (" + inList + ") and (cover is null or cover='');");
  }
} else if (DRY) {
  console.log('DRY sample', JSON.stringify(rows.slice(0, 3).map((r) => ({ id: r.id, title: r.title.slice(0, 20), date: r.date, category: r.category, cover: !!r.coverUrl }))));
}

// 同 crawl-archives：0 条要吵出来，别让"每轮成功但什么都没抓到"静默下去
if (!rows.length) {
  console.log('WARN 分类页 0 条：源站可能改版/被挑战，可用 CRAWLER=browser 走旧实现兜底');
  process.exitCode = 2;
}
console.log(DRY ? 'DRY ' : '', 'seen', seen.size, 'inserted', inserted, 'covers', covers, '| took', Date.now() - t0 + 'ms');
console.log(sql('select count(*) from tool_web_post;'));
} finally {
  if (browser) await browser.close();
}
