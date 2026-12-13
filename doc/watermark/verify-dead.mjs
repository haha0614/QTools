#!/usr/bin/env node
/**
 * 复核 data/detail-dead.json：名单里的帖子是真被源站删了，还是只是域名又轮换了？
 *
 * 为什么需要：2026-12-12 第一次跑补日期时把 94 条判死，用户问「你确定这几条源站都没有吗」，
 * 复核发现 **64 条其实还活着** —— 原因是抓取只跟了 2 跳重定向，而源站当时连跳两次换域名
 * （hprgjquds.cc → ghlikhzn.cc → pbjixtuia.cc），第 3 跳才到真页面。判死的代价是这些帖子
 * 永远拿不到日期、也永远不再被抓正文/封面。
 *
 * 判定：路径保持、最多跟 5 跳；
 *   404 / 302 到 mrds66.com 的图床 / 200 但 <title>Error</title> 空壳页 / 超过 5 跳 → 真死
 *   能拿到 datePublished 的 → 活着（并从名单里剔除）
 *
 * 用法：
 *   node verify-dead.mjs            # 只报告
 *   PRUNE=1 node verify-dead.mjs    # 把活着的从名单里删掉，写回 data/detail-dead.json
 *   BASE=https://xxx CONC=4 node verify-dead.mjs
 */
import fs from 'node:fs';
import { rows } from '../lib/db.mjs';

const ROOT = 'D:/project/QTools-All';
const F = ROOT + '/data/detail-dead.json';
const PRUNE = process.env.PRUNE === '1';
const CONC = Math.max(1, Number(process.env.CONC || 4));
const BASE = (process.env.BASE || '').replace(/\/+$/, '');
const UA = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36';

const dead = JSON.parse(fs.readFileSync(F, 'utf8')).map(String);
const sidOf = new Map(rows("select id, source_id from tool_web_post where source='mrds' and id in (" + (dead.join(',') || '0') + ")").map((r) => [String(r[0]), r[1]]));
const base = BASE || (() => {
  const u = rows("select url from tool_web_post where source='mrds' and url like 'https://%' order by id desc limit 1")[0][0];
  return new URL(u).origin;
})();

async function probe(id) {
  const sid = sidOf.get(String(id));
  if (!sid) return 'gone-无对应行';
  let url = base + '/archives/' + sid + '/';
  for (let hop = 0; hop < 5; hop += 1) {
    let r;
    try { r = await fetch(url, { headers: { 'user-agent': UA }, redirect: 'manual', signal: AbortSignal.timeout(12000) }); }
    catch (e) { return 'NET:' + e.message.slice(0, 16); }
    if (r.status >= 300 && r.status < 400) {
      const loc = r.headers.get('location') || '';
      const target = loc ? new URL(loc, url) : null;
      if (!target || !/^\/archives\/\d+\/?$/.test(target.pathname)) return 'gone-302推广页';
      const to = new URL(loc, url); const from = new URL(url);
      url = to.host === from.host ? to.toString() : to.origin + from.pathname + from.search;
      continue;
    }
    if (r.status === 404) return 'gone-404';
    if (r.status !== 200) return 'gone-HTTP ' + r.status;
    const html = await r.text();
    if (/<title>\s*Error\s*<\/title>/i.test(html)) return 'gone-Error页';
    const m = /"datePublished"\s*:\s*"([^"]+)"/.exec(html);
    return m ? 'ALIVE ' + m[1].slice(0, 10) : '200-无日期';
  }
  return 'gone-超过5跳';
}

const out = [];
let cur = 0;
async function worker() {
  for (;;) {
    const i = cur; cur += 1;
    if (i >= dead.length) return;
    out.push({ id: dead[i], st: await probe(dead[i]) });
  }
}
await Promise.all(Array.from({ length: CONC }, worker));

const by = {};
for (const o of out) { const k = o.st.replace(/ (\d{4}-\d{2}-\d{2})$/, ''); by[k] = (by[k] || 0) + 1; }
console.log('复核结果', JSON.stringify(by));

// NET 的留到下次再判（可能是瞬时超时），不算活着也不算真死
const alive = out.filter((o) => o.st.startsWith('ALIVE'));
const unknown = out.filter((o) => o.st.startsWith('NET:'));
console.log('活着', alive.length, JSON.stringify(alive.slice(0, 8).map((o) => [o.id, o.st])));
if (unknown.length) console.log('网络失败待复核', unknown.length, JSON.stringify(unknown.map((o) => o.id)));

if (PRUNE) {
  const keep = out.filter((o) => !o.st.startsWith('ALIVE') && !o.st.startsWith('NET:')).map((o) => o.id);
  fs.writeFileSync(F, JSON.stringify(keep));
  console.log('名单已更新：' + dead.length + ' → ' + keep.length);
}
