/**
 * 源站抓取的公共层：纯 HTTP 取页 + 列表解析。
 *
 * 为什么不再用浏览器抓列表：列表页是服务端渲染的普通 HTML，实测
 *   /archives/page/1/ 296 条 1014ms、/category/<x>/ 35 条 529ms，
 * 条数与浏览器渲染结果完全一致（浏览器每页要 goto + 固定等待 + 滚动轮询）。
 * 详情页仍交给 refetch-images.mjs（浏览器），正文/播放地址依赖脚本。
 *
 * 浏览器兜底：站点改版或 Cloudflare 挑战时，用 CRAWLER=browser 跑
 * crawl-feeds.browser.mjs / crawl-archives.browser.mjs（旧实现原样保留）。
 */

import crypto from 'node:crypto';

export const UA = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36';

const ENT = { amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: ' ', '#39': "'" };

export function decodeEntities(s) {
  return String(s == null ? '' : s)
    .replace(/&#(\d+);/g, (_, d) => String.fromCharCode(Number(d)))
    .replace(/&(amp|lt|gt|quot|apos|nbsp|#39);/g, (m, k) => ENT[k] || m);
}

export function htmlToText(s) {
  return decodeEntities(String(s == null ? '' : s).replace(/<[^>]*>/g, ' ')).replace(/\s+/g, ' ').trim();
}

export async function fetchText(url, { timeoutMs = 30000, referer = '' } = {}) {
  const headers = {
    'User-Agent': UA,
    'Accept': 'text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8',
    'Accept-Language': 'zh-CN,zh;q=0.9',
  };
  if (referer) headers.Referer = referer;
  const res = await fetch(url, { headers, redirect: 'follow', signal: AbortSignal.timeout(timeoutMs) });
  if (!res.ok) throw new Error('HTTP ' + res.status + ' ' + url);
  return await res.text();
}

/** "2026-12-10T17:30:00+07:00" → "2026 年 12 月 10 日"（库里既有格式，生成列 published_ts 依赖它） */
export function dateToCn(d) {
  return d.getFullYear() + ' 年 ' + (d.getMonth() + 1) + ' 月 ' + d.getDate() + ' 日';
}

export function isoToCnDate(iso) {
  const m = String(iso || '').match(/^(\d{4})-(\d{2})-(\d{2})/);
  if (!m) return '';
  return m[1] + ' 年 ' + Number(m[2]) + ' 月 ' + Number(m[3]) + ' 日';
}

/** 列表卡片：<article> 里找 /archives/<id>/，广告位没有该链接，天然被跳过 */
export function parseCards(html) {
  const out = [];
  for (const art of String(html).matchAll(/<article[\s\S]*?<\/article>/g)) {
    const block = art[0];
    const href = block.match(/href="[^"]*\/archives\/(\d+)\/"/);
    if (!href) continue;
    const id = href[1];
    const h2 = block.match(/<h2[^>]*post-card-title[^>]*>([\s\S]*?)<\/h2>/) || block.match(/<h2[^>]*>([\s\S]*?)<\/h2>/);
    const dateIso = block.match(/itemprop="datePublished"[^>]*content="([^"]+)"/);
    // 分类：与旧实现同口径——只认卡片里的分类链接（列表页的分类标签是纯文本，没有链接）
    const catA = block.match(/<a[^>]+href="[^"]*\/category\/[^"]*"[^>]*>([\s\S]*?)<\/a>/);
    const category = catA ? htmlToText(catA[1]) : '';
    const cover = block.match(/loadBannerDirect\('([^']+)'/);
    out.push({
      id,
      title: htmlToText(h2 ? h2[1] : '').slice(0, 300),
      date: isoToCnDate(dateIso ? dateIso[1] : ''),
      category,
      coverUrl: cover ? cover[1] : '',
    });
  }
  return out;
}

/** 归档页：<span class="time">12-11</span> 标题（只有月日，没有年份） */
export function parseArchives(html) {
  const out = [];
  for (const a of String(html).matchAll(/<a href="\/archives\/(\d+)\/"[^>]*>([\s\S]*?)<\/a>/g)) {
    const text = htmlToText(a[2]);
    const dm = text.match(/^(\d{1,2})-(\d{1,2})\s*(.+)$/);
    if (!dm) continue;
    out.push({ id: a[1], title: dm[3].slice(0, 300), mm: Number(dm[1]), dd: Number(dm[2]) });
  }
  return out;
}

/** RSS：标题/链接/发布时间/id，用于 2 分钟级的增量探测 */
export function parseRss(html) {
  const out = [];
  for (const it of String(html).matchAll(/<item>([\s\S]*?)<\/item>/g)) {
    const b = it[1];
    const link = b.match(/<link>[\s\S]*?\/archives\/(\d+)\/[\s\S]*?<\/link>/);
    if (!link) continue;
    const rawTitle = b.match(/<title>([\s\S]*?)<\/title>/);
    const titled = rawTitle ? rawTitle[1].replace(/^\s*<!\[CDATA\[/, '').replace(/\]\]>\s*$/, '') : '';
    const pub = b.match(/<pubDate>([\s\S]*?)<\/pubDate>/);
    const pubText = pub ? pub[1].trim() : '';
    const d = pubText ? new Date(pubText) : null;
    out.push({
      id: link[1],
      title: htmlToText(titled).slice(0, 300),
      pubDate: pubText,
      date: d && !isNaN(d.getTime()) ? dateToCn(d) : '',
    });
  }
  return out;
}

/**
 * 封面：pic.tukqxb.cn 发的是 AES-128-CBC 密文（Content-Type: binary/octet-stream），
 * 站点靠主题 JS 的 decryptImage() 解出来再转 data URL 显示。直接落盘会得到
 * 前端 <img> 解不开的二进制块——卡片退化成分类占位文字（2026-12-12 的灰卡事故）。
 * key/iv 就是该 JS 里那两串下划线十进制还原出来的 ASCII。
 */
const COVER_KEY = Buffer.from('f5d965df75336270', 'utf8');
const COVER_IV = Buffer.from('97b60394abc2fbe1', 'utf8');

/** 按魔数判断是不是浏览器能解的图片；不是就返回空串 */
export function sniffImage(buf) {
  if (!buf || buf.length < 12) return '';
  if (buf[0] === 0xff && buf[1] === 0xd8 && buf[2] === 0xff) return 'jpeg';
  if (buf[0] === 0x89 && buf[1] === 0x50 && buf[2] === 0x4e && buf[3] === 0x47) return 'png';
  if (buf.toString('latin1', 0, 3) === 'GIF') return 'gif';
  if (buf.toString('latin1', 0, 4) === 'RIFF' && buf.toString('latin1', 8, 12) === 'WEBP') return 'webp';
  if (buf[0] === 0x42 && buf[1] === 0x4d) return 'bmp';
  return '';
}

function decryptCover(buf) {
  try {
    const d = crypto.createDecipheriv('aes-128-cbc', COVER_KEY, COVER_IV);
    return Buffer.concat([d.update(buf), d.final()]);
  } catch {
    return null;
  }
}

/** 取回来的响应：明文图片原样用，密文就解一次；都不是图片则报错（交给重试） */
export function toImage(buf) {
  if (sniffImage(buf)) return buf;
  const plain = decryptCover(buf);
  if (plain && sniffImage(plain)) return plain;
  throw new Error('不是图片 ' + Buffer.from(buf.subarray(0, 4)).toString('hex'));
}

export async function downloadCover(url, destFile, { timeoutMs = 30000, tries = 3 } = {}) {
  let lastErr = 'cover fail';
  for (let i = 1; i <= tries; i++) {
    try {
      const res = await fetch(url, { headers: { 'User-Agent': UA, Referer: 'https://brief.srxsdxui.cc/' }, redirect: 'follow', signal: AbortSignal.timeout(timeoutMs) });
      if (!res.ok) throw new Error('HTTP ' + res.status);
      const buf = toImage(Buffer.from(await res.arrayBuffer()));
      if (buf.length <= 5000) return { bytes: buf.length, written: false, format: sniffImage(buf) };
      const fs = await import('node:fs');
      const path = await import('node:path');
      fs.mkdirSync(path.dirname(destFile), { recursive: true });
      fs.writeFileSync(destFile, buf);
      return { bytes: buf.length, written: true, format: sniffImage(buf) };
    } catch (e) {
      lastErr = String((e && e.message) || e);
      if (i < tries) await new Promise((r) => setTimeout(r, 400 * i));
    }
  }
  throw new Error(lastErr);
}

/** 并发跑一组任务，保持顺序返回 */
export async function mapLimit(items, limit, fn) {
  const out = new Array(items.length);
  let i = 0;
  const workers = Array.from({ length: Math.min(limit, items.length) }, async () => {
    while (true) {
      const k = i++;
      if (k >= items.length) return;
      out[k] = await fn(items[k], k);
    }
  });
  await Promise.all(workers);
  return out;
}