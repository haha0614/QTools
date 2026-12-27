import { sql } from '../lib/db.mjs';
import { fetchText, parseRss } from './lib/collect.mjs';
import { openBrowser } from './lib/browser-fetch.mjs';

/**
 * RSS 增量探测（2 分钟级）
 *
 * /feed/ 只给最新 10 条，但一次 GET 约 2 秒，足够把"新帖可见延迟"从 20-30 分钟压到 1-2 分钟。
 * 只负责"发现 + 落最小行"：标题/日期/URL；分类与正文/播放地址交给后台 detail drain（refetch-images.mjs）。
 * 输出 NEW=<id,id...> 与 SATURATED=<0|1> 给 resign-sidecar 用：
 *   - NEW 里的 id 进详情队列
 *   - SATURATED=1 表示 10 条全是新的（RSS 被截断），需要马上跑一轮完整列表
 *
 * 纯 HTTP 被 Cloudflare 挑战挡住：CRAWLER=browser 用无头 Chrome 取回 XML 原文再 parseRss；
 * 未设 CRAWLER 时先试 HTTP，失败/0 条自动退回浏览器。
 */

const BASE = process.env.BASE || 'https://able.nwfuhxhj.cc';
const USE_BROWSER = process.env.CRAWLER === 'browser';
const esc = (s) => String(s == null ? '' : s).replace(/\\/g, '\\\\').replace(/'/g, "''");

async function fetchFeedViaBrowser() {
  const br = await openBrowser();
  try {
    return await br.text(BASE + '/feed/', { timeoutMs: 60000 });
  } finally {
    await br.close();
  }
}

let items = [];
try {
  if (!USE_BROWSER) {
    try {
      items = parseRss(await fetchText(BASE + '/feed/', { timeoutMs: 20000 }));
    } catch (e) {
      console.log('rss http fail', String((e && e.message) || e).slice(0, 100), '-> browser');
    }
  }
  if (USE_BROWSER || !items.length) items = parseRss(await fetchFeedViaBrowser());
} catch (e) {
  console.log('rss fail', String((e && e.message) || e).slice(0, 100));
  console.log('NEW=');
  console.log('SATURATED=0');
  process.exit(0);
}

const ids = items.map((i) => i.id);
let have = new Set();
if (ids.length) {
  const list = ids.map((id) => "'" + esc(id) + "'").join(',');
  have = new Set(sql('select source_id from tool_web_post where source_id in (' + list + ');').trim().split('\n').filter(Boolean).map((l) => l.trim()));
}
const fresh = items.filter((i) => !have.has(i.id));

if (fresh.length) {
  let rank = Number(sql('select coalesce(max(source_rank),0) from tool_web_post;').trim()) || 0;
  const vals = fresh.map((i) => {
    rank += 1;
    return "('mrds','" + esc(i.id) + "','" + esc(i.title) + "','" + esc(i.date) + "','" + esc(BASE + '/archives/' + i.id + '/') + "'," + rank + ')';
  });
  sql('insert ignore into tool_web_post (source, source_id, title, published_at, url, source_rank) values ' + vals.join(',') + ';');
}

console.log('rss items', items.length, 'new', fresh.length);
console.log('NEW=' + fresh.map((i) => i.id).join(','));
// sidecar 的详情队列按「本站主键 id」排队（ROWID），不是源站 id —— 这里直接回填成主键，免得排空去抓错行
if (fresh.length) {
  const list = fresh.map((i) => "'" + esc(i.id) + "'").join(',');
  const rowIds = sql('select id from tool_web_post where source_id in (' + list + ') order by id;').trim().split('\n').map((l) => l.trim()).filter(Boolean);
  console.log('ROWIDS=' + rowIds.join(','));
}
// 10 条全中 = RSS 只给了最近 10 条，可能还有更早的新帖没被发现
console.log('SATURATED=' + (items.length >= 10 && fresh.length === items.length ? 1 : 0));