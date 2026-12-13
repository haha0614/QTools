#!/usr/bin/env node
/**
 * 给「只有月日、没有年份」的历史帖补年份（写 published_at → published_ts 生成列自动跟上）。
 *
 * 为什么需要：归档列表页只给「12 月 31 日」，crawl 不硬推年份（会造假数据）；
 * 详情页里有 JSON-LD "datePublished":"2025-12-31T23:45:00+07:00"（以及 <li><time>2025 年 12 月 31 日</time>），
 * 这是唯一可信的完整日期来源。此前只有 infer-dates.mjs（按归档顺序推算年份）且没有任何调度在跑，
 * 于是「已有日期」进度条只随新帖涨、8104 条历史帖永远卡着（HANDOFF §41）。
 *
 * 用法：
 *   node backfill-dates.mjs                  # 补完全部待补的
 *   node backfill-dates.mjs 60               # 只补 60 条（watchdog 每轮喂一个小数字）
 *   LIMIT=20 node backfill-dates.mjs         # 同上，env 写法
 *   DRY=1 node backfill-dates.mjs 20         # 只看会写什么，不落库
 *   CONC=6 BASE=https://xxxx.node backfill-dates.mjs
 * 退出码：0 正常（含「上一轮还在跑」「没有待补」）；1 有网络/写库异常。
 */
import fs from 'node:fs';
import path from 'node:path';
import { rows, sql } from '../lib/db.mjs';

const HERE = path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1'));
const ROOT = path.resolve(HERE, '../../..');
const LIMIT = Math.max(1, Number(process.argv[2] || process.env.LIMIT || 20000));
const CONC = Math.max(1, Number(process.env.CONC || 4));
const DRY = process.env.DRY === '1';
const TIMEOUT = Number(process.env.TIMEOUT || 12000);
const UA = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36';
const LOCK = path.join(ROOT, 'data/.backfill-dates.lock');

// 锁：watchdog 每 5 分钟发起一轮，上一轮没跑完就别叠（30 分钟没动静视为僵尸锁）
if (!DRY) {
  try {
    const age = Date.now() - fs.statSync(LOCK).mtimeMs;
    if (age < 30 * 60 * 1000) { console.log('上一轮还在跑（锁 ' + Math.round(age / 1000) + 's），本轮退出'); process.exit(0); }
  } catch { /* 没有锁就是没在跑 */ }
  fs.writeFileSync(LOCK, String(process.pid));
  process.on('exit', () => { try { fs.unlinkSync(LOCK); } catch { /* 已被清掉 */ } });
}

// 源站已删的老帖（302 跳宣传图）：data/detail-dead.json 里存的是**帖子 id**，和 refetch-images.mjs 共用
const DEAD_FILE = path.join(ROOT, 'data/detail-dead.json');
const DEAD_IDS = (() => { try { return new Set(JSON.parse(fs.readFileSync(DEAD_FILE, 'utf8')).map(String)); } catch { return new Set(); } })();
function markDead(id) {
  if (DRY || DEAD_IDS.has(String(id))) return;
  DEAD_IDS.add(String(id));
  try { fs.writeFileSync(DEAD_FILE, JSON.stringify([...DEAD_IDS])); } catch { /* 清单写不进去不影响本轮 */ }
}

/** 源站域名会轮换：默认取库里最新一条帖子的 host（crawl 每轮都在写它），env BASE 可覆盖 */
async function currentBase() {
  if (process.env.BASE) return process.env.BASE;
  try {
    const r = await rows("select url from tool_web_post where source='mrds' and url like 'https://%' order by id desc limit 1");
    if (r.length && r[0][0]) return new URL(r[0][0]).origin;
  } catch { /* 落到老域名 */ }
  return 'https://able.nwfuhxhj.cc';
}
const BASE = (await currentBase()).replace(/\/+$/, '');

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const pad = (n) => String(n).padStart(2, '0');

/** '2025-12-31T23:45:00+07:00' → { y, m, d, hh, mm, ss }（取源站本地时间，不做时区换算） */
function fromIso(s) {
  const m = /^(\d{4})-(\d{2})-(\d{2})(?:[ T](\d{2}):(\d{2})(?::(\d{2}))?)?/.exec(s || '');
  if (!m) return null;
  return { y: +m[1], m: +m[2], d: +m[3], hh: +(m[4] || 0), mm: +(m[5] || 0), ss: +(m[6] || 0) };
}

/** 详情页抽发布时刻：优先 JSON-LD datePublished，退回 <li><time>YYYY 年 M 月 D 日</time> */
function parsePosted(html) {
  const j = /"datePublished"\s*:\s*"([^"]+)"/.exec(html);
  if (j) { const t = fromIso(j[1]); if (t) return { ...t, via: 'jsonld' }; }
  const t = /<time>\s*(\d{4})\s*年\s*(\d{1,2})\s*月\s*(\d{1,2})\s*日\s*<\/time>/.exec(html);
  if (t) return { y: +t[1], m: +t[2], d: +t[3], hh: 0, mm: 0, ss: 0, via: 'time-tag' };
  return null;
}

/**
 * 抓详情页。**必须手动处理重定向**：
 *   - 帖子被删 → 302 到 https://www.mrds66.com//upload_01/... 的宣传图；自动跟随会让 fetch 卡在
 *     不可达的图床上，一次 25 秒 ×2 重试，整轮被拖成几小时（实测 0.5 条/秒）
 *   - 源站域名轮换 → 301 到另一台主机同名路径，跟一次即可
 */
async function fetchHtml(url, depth = 0) {
  let last = '';
  for (let i = 0; i < 2; i += 1) {
    try {
      const r = await fetch(url, { headers: { 'user-agent': UA, referer: BASE + '/' }, redirect: 'manual', signal: AbortSignal.timeout(TIMEOUT) });
      if (r.status >= 300 && r.status < 400) {
        const loc = r.headers.get('location') || '';
        // 被删的帖子会被 302 到各种推广页（图床 mrds66.com、随机域名 + .html、甚至带端口的垃圾站），
        // 只有仍然指回 /archives/<数字>/ 的跳转才值得跟（那是域名轮换）
        const target = loc ? new URL(loc, url) : null;
        if (!target || !/^\/archives\/\d+\/?$/.test(target.pathname)) return { dead: true, status: r.status };
        if (loc && depth < 5) {
          // 301 是域名轮换：别直接用 Location 的 path（源站偶尔把路径改短/改写），
          // 只换主机、保留原路径，免得跟到别的帖子或空页
          const to = new URL(loc, url);
          const from = new URL(url);
          const next = to.host === from.host ? to.toString() : to.origin + from.pathname + from.search;
          return fetchHtml(next, depth + 1);
        }
        return { dead: true, status: r.status };
      }
      if (r.status === 404) return { dead: true, status: 404 };
      if (!r.ok) { last = 'HTTP ' + r.status; await sleep(300 * (i + 1)); continue; }
      const html = await r.text();
      // 镜像主机会把已删的帖子渲染成 WordPress 的 <title>Error</title> 空壳页（200 + 约 1.2KB），
      // 这种也算死链，否则每轮都白抓一次
      if (html.length < 4000 && /<title>\s*Error\s*<\/title>/i.test(html)) return { dead: true, status: r.status };
      return { html, status: r.status };
    } catch (e) { last = e.message; await sleep(300 * (i + 1)); }
  }
  return { error: last || 'retries exhausted' };
}

let cand;
try {
  cand = rows(
    `select id, source_id, left(published_at, 20) at from tool_web_post
      where source = 'mrds' and published_ts is null and published_at is not null
        and source_id is not null and source_id <> ''
      order by source_rank asc, id asc`,
  );
} catch (e) { console.log('查库失败：' + e.message); process.exit(1); }
// 判死的帖子永远 published_ts is null，会一直堵在队头 —— 所以先整表取待补、在内存里剔掉死链再截断 LIMIT
const alive = cand.filter(([id]) => !DEAD_IDS.has(String(id)));
const todo = alive.slice(0, LIMIT);
console.log(`BASE ${BASE}｜待补 ${cand.length} 条（死链 ${cand.length - alive.length} 条已跳过），本轮取 ${todo.length} 条，并发 ${CONC}${DRY ? '，DRY 不落库' : ''}`);
if (!todo.length) process.exit(0);

const stat = { ok: 0, jsonld: 0, timetag: 0, mismatch: 0, dead: 0, nodate: 0, error: 0, wrote: 0 };
let cursor = 0;
const mismatchSamples = [];
const nodateSamples = [];

async function worker() {
  for (;;) {
    const i = cursor;
    cursor += 1;
    if (i >= todo.length) return;
    const [id, sourceId, at] = todo[i];
    const got = await fetchHtml(BASE + '/archives/' + sourceId + '/');
    if (got.dead) { stat.dead += 1; markDead(id); continue; }
    if (got.error) { stat.error += 1; if (stat.error <= 10) console.log('ERR', id, sourceId, got.error.slice(0, 60)); continue; }
    const t = parsePosted(got.html);
    if (!t) {
      stat.nodate += 1;
      if (nodateSamples.length < 6) nodateSamples.push([id, sourceId]);
      continue;
    }
    // 证据自检：源站日期必须和归档页写的月日一致，否则是选择器抓错了，宁可不写
    const lm = /(\d{1,2})\s*月\s*(\d{1,2})\s*日/.exec(String(at || ''));
    if (lm && (+lm[1] !== t.m || +lm[2] !== t.d)) {
      stat.mismatch += 1;
      if (mismatchSamples.length < 8) mismatchSamples.push([id, sourceId, at, `${t.y}-${pad(t.m)}-${pad(t.d)}`, t.via]);
      continue;
    }
    stat.ok += 1;
    if (t.via === 'jsonld') stat.jsonld += 1; else stat.timetag += 1;
    const atText = `${t.y} 年 ${t.m} 月 ${t.d} 日`;
    const full = `${t.y}-${pad(t.m)}-${pad(t.d)} ${pad(t.hh)}:${pad(t.mm)}:${pad(t.ss)}`;
    if (DRY) { if (stat.ok <= 5) console.log('DRY', id, sourceId, at, '→', atText, full); continue; }
    try {
      // published_at 写进年份后 published_ts 生成列自动产出日期；date_inferred 留 0（源站原文，不是推算）
      sql(`update tool_web_post set published_at = '${atText}', published_full = '${full}', date_inferred = 0 where id = ${id} and published_ts is null`);
      stat.wrote += 1;
    } catch (e) { stat.error += 1; console.log('SQLERR', id, String(e.message).slice(0, 90)); }
    if (stat.wrote % 200 === 0) console.log(`  进度 ${stat.wrote} 条已写（jsonld ${stat.jsonld} / time ${stat.timetag}）`);
  }
}

await Promise.all(Array.from({ length: CONC }, worker));
console.log('结果', JSON.stringify(stat));
if (mismatchSamples.length) console.log('月日不一致样例', JSON.stringify(mismatchSamples));
if (nodateSamples.length) console.log('详情页无日期样例', JSON.stringify(nodateSamples));
try { console.log('剩余无日期', rows("select count(*) from tool_web_post where source='mrds' and published_ts is null")[0][0]); }
catch { console.log('剩余无日期 ?'); }
process.exit(stat.error > 0 ? 1 : 0);
