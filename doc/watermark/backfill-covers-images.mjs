/**
 * 2026-12-26：回填坏封面 + 修复正文里的 blob:/占位图（一次)性修复脚本，可重复运行/断点续跑。
 *
 * 背景：源站列表改版后真实封面地址只在 z-bg-loader-url / meta[itemprop=image]，
 * 详情页图片 src 变成 blob: 或 /usr/plugins/tbxw/zw.png 占位，真实地址在 z-image-loader-url；
 * 旧 refetch-images 把 DOM src 当图片地址写进 content/cover，导致 4.87 万条坏封面和 12,107 条坏正文。
 *
 * 用法（在仓库根执行）：
 *   ./tools/node/node.exe QTools/doc/watermark/backfill-covers-images.mjs
 *   MODE=covers LIMIT=10 DRY=1 ...   // 只预览前 10 条封面
 *   MODE=content LIMIT=5 ...         // 只修前 5 条正文
 *   MODE=all REBUILD_MAP=1 ...       // 强制重抓首页映射
 *   MODE=cleanup ...                 // 对仍含坏图的正文行做收尾：死页清掉占位图块，活页尽量恢复能下的图
 *
 * 步骤：
 *   1. 抓首页 1..maxPage 的卡片，建 source_id -> 真实封面 URL 映射（缓存 data/tmp/backfill-cover-map.json）
 *   2. 对 bad cover 行下载解密到 /web/<sid>/cover.jpg（详情页 meta[itemprop=image] 兜底）并更新 DB cover
 *   3. 对 bad content 行纯 HTTP 抓详情（自动解 JS PoW 挑战），从第一个 .post-content 抽真实图，
 *      下载解密到 /web/<sid>/pN.jpg，保留原文字 blocks 重建 content，更新 image_count；
 *      任一张下载失败整行不更新，下次运行重试；页面无图时清掉坏 image blocks 并置 image_count=0。
 *
 * 不做：不改文字内容、不改 content_text、不碰已有正常 /web/ 封面；不写 schema。
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { rows, execStdin } from '../lib/db.mjs';
import { fetchText, parseCards, extractPostContentHtml, extractContentImages, extractDetailCover, extractDetailCoverInline, downloadCover, sniffImage, mapLimit } from './lib/collect.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(HERE, '../../..');
const WEBROOT = process.env.QTOOLS_WEBROOT || path.join(ROOT, 'data/media/web');
const TMP_DIR = path.join(ROOT, 'data/tmp');
const MAP_FILE = path.join(TMP_DIR, 'backfill-cover-map.json');
const FAIL_FILE = path.join(TMP_DIR, 'backfill-failures.jsonl');
const MODE = String(process.env.MODE || 'all').toLowerCase();
const DRY = process.env.DRY === '1';
const LIMIT = Number(process.env.LIMIT || 0);
const REBUILD_MAP = process.env.REBUILD_MAP === '1';
const PAGE_CONCURRENCY = Math.max(1, Number(process.env.PAGE_CONCURRENCY || 6));
const COVER_CONCURRENCY = Math.max(1, Number(process.env.COVER_CONCURRENCY || 6));
const ROW_CONCURRENCY = Math.max(1, Number(process.env.ROW_CONCURRENCY || 4));
const BATCH_COVER = Math.max(1, Number(process.env.BATCH_COVER || 120));
const BATCH_CONTENT = Math.max(1, Number(process.env.BATCH_CONTENT || 20));
const MAX_PAGES = Number(process.env.MAX_PAGES || 0);
const BAD_COVER = "(cover is null or cover='' or cover like 'blob:%' or cover like '%/usr/%')";
const BAD_CONTENT = "(content like '%blob:%' or content like '%/usr/plugins/tbxw/zw.png%')";
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const esc = (s) => String(s == null ? '' : s).replace(/\\/g, '\\\\').replace(/'/g, "''");
const cleanSid = (sid) => String(sid || '').replace(/[^0-9A-Za-z_-]/g, '');

function resolveBase() {
  if (process.env.BASE) return process.env.BASE.replace(/\/+$/, '');
  try {
    const u = rows("select url from tool_web_post where source='mrds' order by id desc limit 1")[0]?.[0] || '';
    if (u) return new URL(u).origin;
  } catch (e) { /* 落到下面 */ }
  return 'https://being.yjilduhk.cc';
}
const BASE = resolveBase();

function logFail(stage, id, sid, message) {
  try {
    fs.mkdirSync(TMP_DIR, { recursive: true });
    fs.appendFileSync(FAIL_FILE, JSON.stringify({ at: new Date().toISOString(), stage, id, sid, message: String(message).slice(0, 300) }) + '\n');
  } catch (e) { /* 日志失败不影响任务 */ }
}

function validImageFile(file) {
  try {
    const st = fs.statSync(file);
    if (!st.isFile() || st.size <= 2000) return false;
    const fd = fs.openSync(file, 'r');
    const buf = Buffer.alloc(16);
    const n = fs.readSync(fd, buf, 0, 16, 0);
    fs.closeSync(fd);
    return n >= 12 && !!sniffImage(buf);
  } catch (e) { return false; }
}

function saveMap(map, complete = false) {
  try {
    fs.mkdirSync(TMP_DIR, { recursive: true });
    fs.writeFileSync(MAP_FILE, JSON.stringify({ complete, savedAt: new Date().toISOString(), count: Object.keys(map).length, map }));
  } catch (e) { console.log('save map fail', e.message); }
}

async function buildCoverMap() {
  let map = {}, complete = false;
  try {
    const j = JSON.parse(fs.readFileSync(MAP_FILE, 'utf8'));
    if (j && j.map && typeof j.map === 'object') { map = j.map; complete = !!j.complete; }
    else if (j && typeof j === 'object') { map = j; complete = false; }
  } catch (e) { map = {}; }
  if (!REBUILD_MAP && complete && Object.keys(map).length > 1000) {
    console.log('using cached cover map:', Object.keys(map).length, 'sids');
    return map;
  }
  map = {};
  const t0 = Date.now();
  const home = await fetchText(BASE + '/');
  let maxPage = 1;
  for (const m of home.matchAll(/\/page\/(\d+)\//g)) maxPage = Math.max(maxPage, Number(m[1]));
  if (MAX_PAGES) maxPage = Math.min(maxPage, MAX_PAGES);
  for (const c of parseCards(home)) if (c.coverUrl) map[c.id] = c.coverUrl;
  console.log('cover map: base', BASE, 'maxPage', maxPage, 'page1 cards', parseCards(home).length, 'withCover', Object.keys(map).length);
  const pages = [];
  for (let p = 2; p <= maxPage; p++) pages.push(p);
  let done = 1, failedPages = 0;
  for (let i = 0; i < pages.length; i += PAGE_CONCURRENCY) {
    const chunk = pages.slice(i, i + PAGE_CONCURRENCY);
    const results = await Promise.all(chunk.map(async (p) => {
      const u = BASE + '/page/' + p + '/';
      for (let t = 0; t < 3; t++) {
        try { return parseCards(await fetchText(u)); }
        catch (e) { if (t === 2) { console.log('map page fail', p, String(e.message).slice(0, 100)); return null; } await sleep(700 * (t + 1)); }
      }
      return null;
    }));
    for (const cards of results) {
      if (cards === null) { failedPages++; continue; }
      for (const c of cards) if (c.coverUrl) map[c.id] = c.coverUrl;
    }
    done += chunk.length;
    if ((i / PAGE_CONCURRENCY) % 20 === 0) {
      saveMap(map, false);
      const elapsed = ((Date.now() - t0) / 1000).toFixed(0);
      console.log(`cover map progress ${done}/${maxPage} pages, sids ${Object.keys(map).length}, failedPages ${failedPages}, ${elapsed}s`);
    }
  }
  saveMap(map, true);
  console.log('cover map done:', Object.keys(map).length, 'sids, failedPages', failedPages, 'ms', Date.now() - t0);
  return map;
}

async function getDetailCandidates(row, cache, force = false) {
  if (!force && cache.has(row.sid)) return cache.get(row.sid);
  const out = { urls: [], inline: null };
  try {
    const html = await fetchText(row.url);
    const c = extractDetailCover(html);
    if (c) out.urls.push(c);
    const box = extractPostContentHtml(html);
    for (const it of extractContentImages(box || '')) {
      if (it.kind === 'remote' && it.url && !out.urls.includes(it.url)) out.urls.push(it.url);
    }
    out.inline = extractDetailCoverInline(html);
  } catch (e) { /* 死页/网络失败：没有候选 */ }
  cache.set(row.sid, out);
  return out;
}

async function runCovers(map) {
  console.log('== covers ==', DRY ? '(dry)' : '');
  const total = Number(rows(`select count(*) from tool_web_post where source='mrds' and ${BAD_COVER}`)[0]?.[0] || 0);
  console.log('bad cover rows', total, LIMIT ? 'limit ' + LIMIT : '');
  const t0 = Date.now();
  let lastId = 0, done = 0, ok = 0, fail = 0, noUrl = 0, reused = 0;
  const detailCache = new Map();
  while (true) {
    const remain = LIMIT ? LIMIT - done : BATCH_COVER;
    if (remain <= 0) break;
    const lim = Math.min(BATCH_COVER, remain);
    const list = rows(`select id, source_id, cover, url from tool_web_post where source='mrds' and ${BAD_COVER} and id>${lastId} order by id limit ${lim}`);
    if (!list.length) break;
    const results = await mapLimit(list, COVER_CONCURRENCY, async ([id, sidRaw, cover, url]) => {
      const sid = cleanSid(sidRaw);
      if (!sid) return { error: 'bad sid' };
      const candidates = [];
      const tried = new Set();
      let inlineCover = null;
      let detailLoaded = false;
      const loadDetail = async () => {
        if (detailLoaded) return;
        const d = await getDetailCandidates({ sid, url }, detailCache);
        for (const u of d.urls) if (!candidates.includes(u)) candidates.push(u);
        inlineCover = d.inline || null;
        detailLoaded = true;
      };
      try {
        const mapUrl = map[sidRaw] || map[sid] || '';
        if (mapUrl) candidates.push(mapUrl);
        if (!candidates.length) await loadDetail();
        if (!candidates.length && !inlineCover) return { error: 'no cover url' };
        if (DRY) return { ok: true };
        const dst = path.join(WEBROOT, sid, 'cover.jpg');
        let have = validImageFile(dst);
        let wasReused = have;
        let lastErr = 'no usable cover';
        if (!have) {
          for (let ci = 0; ci < candidates.length; ci++) {
            const u = candidates[ci];
            if (tried.has(u)) continue;
            tried.add(u);
            try {
              const r = await downloadCover(u, dst, { tries: 3, minBytes: 2000, referer: '' });
              if (r && r.written && validImageFile(dst)) { have = true; break; }
              lastErr = 'small ' + (r && r.bytes);
            } catch (e) {
              lastErr = String((e && e.message) || e);
            }
            if (ci === candidates.length - 1 && !detailLoaded) await loadDetail();
          }
          if (!have && inlineCover) {
            fs.mkdirSync(path.dirname(dst), { recursive: true });
            fs.writeFileSync(dst, inlineCover);
            have = validImageFile(dst);
          }
          if (!have) {
            const p1 = path.join(WEBROOT, sid, 'p1.jpg');
            if (validImageFile(p1)) {
              fs.mkdirSync(path.dirname(dst), { recursive: true });
              fs.copyFileSync(p1, dst);
              have = validImageFile(dst);
            }
          }
        }
        if (!have) return { error: tried.size ? lastErr : 'not written/valid' };
        return { ok: true, reused: wasReused, sql: `update tool_web_post set cover='/web/${sid}/cover.jpg' where id=${Number(id)};` };
      } catch (e) {
        return { error: String(e.message || e).slice(0, 160) };
      }
    });
    const changes = [];
    for (let i = 0; i < results.length; i++) {
      const r = results[i];
      const [id, sid] = list[i];
      if (r && r.ok) {
        ok++; if (r.reused) reused++;
        if (r.sql) changes.push(r.sql);
      } else {
        fail++; if (r && /no cover url/.test(r.error || '')) noUrl++;
        const msg = (r && r.error) || 'unknown';
        logFail('cover', id, sid, msg);
        if (fail <= 30) console.log('cover fail', id, sid, msg);
      }
    }
    if (changes.length && !DRY) await execStdin(changes.join('\n'));
    done += list.length;
    lastId = Number(list[list.length - 1][0]);
    const sec = ((Date.now() - t0) / 1000).toFixed(0);
    console.log(`covers ${done}/${LIMIT || total} ok ${ok} fail ${fail} noUrl ${noUrl} reused ${reused} ${sec}s`);
  }
  console.log('covers DONE:', { done, ok, fail, noUrl, reused, dry: DRY, ms: Date.now() - t0 });
}

/** 收尾：仍含坏图的正文行。死页（404/410/Error 页/无正文块）清掉坏图块保留文字；活页尽量下载能下的图，失败的图跳过不写坏 URL。 */
async function runCleanup() {
  console.log('== cleanup ==', DRY ? '(dry)' : '', 'base', BASE);
  const total = Number(rows(`select count(*) from tool_web_post where source='mrds' and ${BAD_CONTENT}`)[0]?.[0] || 0);
  console.log('bad content rows', total, LIMIT ? 'limit ' + LIMIT : '');
  const t0 = Date.now();
  let lastId = 0, done = 0, ok = 0, fail = 0, deadRows = 0, wroteTotal = 0, missingTotal = 0;
  while (true) {
    const remain = LIMIT ? LIMIT - done : BATCH_CONTENT;
    if (remain <= 0) break;
    const lim = Math.min(BATCH_CONTENT, remain);
    const list = rows(`select id, source_id, url, image_count, hex(content) from tool_web_post where source='mrds' and ${BAD_CONTENT} and id>${lastId} order by id limit ${lim}`);
    if (!list.length) break;
    const results = await mapLimit(list, ROW_CONCURRENCY, async ([id, sidRaw, url, oldIc, hex]) => {
      const sid = cleanSid(sidRaw);
      try {
        if (!sid) throw new Error('bad sid');
        const blocks = parseBlocks(hex);
        if (blocks === null) throw new Error('content JSON parse failed');
        const nonImage = blocks.filter((b) => b && b.type !== 'image');
        let html = '';
        let dead = false, deadReason = '';
        try {
          html = await fetchText(url);
        } catch (e) {
          const m = String((e && e.message) || e);
          if (/HTTP (404|410)\b/.test(m)) { dead = true; deadReason = m; }
          else throw e;
        }
        let picked = [];
        if (!dead) {
          const box = extractPostContentHtml(html);
          if (!box || /<title>\s*Error\s*<\/title>/i.test(html)) { dead = true; deadReason = 'dead page'; }
          else picked = extractContentImages(box);
        }
        if (dead) {
          if (DRY) return { ok: true, dead: true, wrote: 0, missing: 0 };
          const json = JSON.stringify(nonImage);
          return { ok: true, dead: true, wrote: 0, missing: 0, sql: `update tool_web_post set content='${esc(json)}', image_count=0 where id=${Number(id)};` };
        }
        const dir = path.join(WEBROOT, sid);
        const local = [];
        let missing = 0;
        for (let n = 0; n < picked.length; n++) {
          const it = picked[n];
          const file = 'p' + (n + 1) + '.jpg';
          const dst = path.join(dir, file);
          try {
            if (it.kind === 'inline') {
              const comma = it.src.indexOf(',');
              const buf = Buffer.from(it.src.slice(comma + 1), 'base64');
              if (buf.length <= 2000 || !sniffImage(buf)) throw new Error('inline invalid');
              const have = validImageFile(dst) && fs.statSync(dst).size === buf.length;
              if (!have) { fs.mkdirSync(dir, { recursive: true }); fs.writeFileSync(dst, buf); }
              local.push('/web/' + sid + '/' + file);
            } else {
              if (!validImageFile(dst)) {
                const r = await downloadCover(it.url, dst, { tries: 3, minBytes: 2000, referer: '' });
                if (!r.written) throw new Error('small ' + r.bytes);
              }
              if (!validImageFile(dst)) throw new Error('invalid file');
              local.push('/web/' + sid + '/' + file);
            }
          } catch (e) {
            missing++;
          }
        }
        if (DRY) return { ok: true, dead: false, wrote: local.length, missing, picked: picked.length };
        const next = nonImage.concat(local.map((u) => ({ type: 'image', url: u })));
        const sqlText = `update tool_web_post set content='${esc(JSON.stringify(next))}', image_count=${local.length} where id=${Number(id)};`;
        return { ok: true, dead: false, wrote: local.length, missing, picked: picked.length, sql: sqlText };
      } catch (e) {
        return { error: String(e.message || e).slice(0, 180), id, sid };
      }
    });
    const changes = [];
    for (let i = 0; i < results.length; i++) {
      const r = results[i];
      const [id, sid] = list[i];
      if (r && r.ok) {
        ok++;
        if (r.dead) deadRows++;
        wroteTotal += r.wrote || 0;
        if (r.missing) {
          missingTotal += r.missing;
          logFail('cleanup-missing', id, sid, `missing images ${r.missing}/${r.picked}`);
        }
        if (r.sql) changes.push(r.sql);
      } else {
        fail++;
        const msg = (r && r.error) || 'unknown';
        logFail('cleanup', id, sid, msg);
        if (fail <= 40) console.log('cleanup fail', id, sid, msg);
      }
    }
    if (changes.length && !DRY) await execStdin(changes.join('\n'));
    done += list.length;
    lastId = Number(list[list.length - 1][0]);
    const sec = ((Date.now() - t0) / 1000).toFixed(0);
    console.log(`cleanup ${done}/${LIMIT || total} ok ${ok} fail ${fail} dead ${deadRows} imgs ${wroteTotal} missing ${missingTotal} ${sec}s`);
  }
  console.log('cleanup DONE:', { done, ok, fail, deadRows, wroteTotal, missingTotal, dry: DRY, ms: Date.now() - t0 });
}

function parseBlocks(hex) {
  try {
    const raw = Buffer.from(String(hex || ''), 'hex').toString('utf8');
    const v = JSON.parse(raw);
    return Array.isArray(v) ? v : [];
  } catch (e) { return null; }
}

async function runContent() {
  console.log('== content ==', DRY ? '(dry)' : '', 'base', BASE);
  const total = Number(rows(`select count(*) from tool_web_post where source='mrds' and ${BAD_CONTENT}`)[0]?.[0] || 0);
  console.log('bad content rows', total, LIMIT ? 'limit ' + LIMIT : '');
  const t0 = Date.now();
  let lastId = 0, done = 0, ok = 0, fail = 0, cleared = 0, imgTotal = 0;
  while (true) {
    const remain = LIMIT ? LIMIT - done : BATCH_CONTENT;
    if (remain <= 0) break;
    const lim = Math.min(BATCH_CONTENT, remain);
    const list = rows(`select id, source_id, url, image_count, hex(content) from tool_web_post where source='mrds' and ${BAD_CONTENT} and id>${lastId} order by id limit ${lim}`);
    if (!list.length) break;
    const results = await mapLimit(list, ROW_CONCURRENCY, async ([id, sidRaw, url, oldIc, hex]) => {
      const sid = cleanSid(sidRaw);
      try {
        if (!sid) throw new Error('bad sid');
        const blocks = parseBlocks(hex);
        if (blocks === null) throw new Error('content JSON parse failed');
        const nonImage = blocks.filter((b) => b && b.type !== 'image');
        const html = await fetchText(url);
        const box = extractPostContentHtml(html);
        if (!box) throw new Error('no .post-content');
        const picked = extractContentImages(box);
        if (DRY) return { ok: true, picked: picked.length, cleared: picked.length === 0 };
        const dir = path.join(WEBROOT, sid);
        const local = [];
        const errors = [];
        for (let n = 0; n < picked.length; n++) {
          const it = picked[n];
          const file = 'p' + (n + 1) + '.jpg';
          const dst = path.join(dir, file);
          if (it.kind === 'inline') {
            try {
              const comma = it.src.indexOf(',');
              const buf = Buffer.from(it.src.slice(comma + 1), 'base64');
              if (buf.length <= 2000 || !sniffImage(buf)) throw new Error('inline invalid');
              const have = validImageFile(dst) && fs.statSync(dst).size === buf.length;
              if (!have) { fs.mkdirSync(dir, { recursive: true }); fs.writeFileSync(dst, buf); }
              local.push('/web/' + sid + '/' + file);
            } catch (e) { errors.push(String(e.message || e)); }
          } else {
            try {
              if (!validImageFile(dst)) {
                const r = await downloadCover(it.url, dst, { tries: 3, minBytes: 2000, referer: '' });
                if (!r.written) throw new Error('small ' + r.bytes);
              }
              if (!validImageFile(dst)) throw new Error('invalid file');
              local.push('/web/' + sid + '/' + file);
            } catch (e) { errors.push(String(e.message || e)); }
          }
        }
        if (errors.length) throw new Error('images ' + errors.length + '/' + picked.length + ': ' + errors[0]);
        const next = nonImage.concat(local.map((u) => ({ type: 'image', url: u })));
        const json = JSON.stringify(next);
        const sqlText = `update tool_web_post set content='${esc(json)}', image_count=${local.length} where id=${Number(id)};`;
        return { ok: true, picked: picked.length, wrote: local.length, cleared: picked.length === 0, sql: sqlText };
      } catch (e) {
        return { error: String(e.message || e).slice(0, 180), id, sid };
      }
    });
    const changes = [];
    for (let i = 0; i < results.length; i++) {
      const r = results[i];
      const [id, sid] = list[i];
      if (r && r.ok) {
        ok++; imgTotal += r.wrote || 0; if (r.cleared) cleared++;
        if (r.sql) changes.push(r.sql);
      } else {
        fail++;
        const msg = (r && r.error) || 'unknown';
        logFail('content', id, sid, msg);
        if (fail <= 40) console.log('content fail', id, sid, msg);
      }
    }
    if (changes.length && !DRY) await execStdin(changes.join('\n'));
    done += list.length;
    lastId = Number(list[list.length - 1][0]);
    const sec = ((Date.now() - t0) / 1000).toFixed(0);
    console.log(`content ${done}/${LIMIT || total} ok ${ok} fail ${fail} cleared ${cleared} imgs ${imgTotal} ${sec}s`);
  }
  console.log('content DONE:', { done, ok, fail, cleared, imgTotal, dry: DRY, ms: Date.now() - t0 });
}

console.log('backfill start', new Date().toISOString(), { MODE, DRY, LIMIT, BASE, WEBROOT });
if (MODE === 'covers' || MODE === 'all') {
  const map = await buildCoverMap();
  await runCovers(map);
}
if (MODE === 'content' || MODE === 'all') {
  await runContent();
}
if (MODE === 'cleanup') {
  await runCleanup();
}
console.log('backfill done', new Date().toISOString());
