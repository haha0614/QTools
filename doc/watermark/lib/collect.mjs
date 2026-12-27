/**
 * 源站抓取的公共层：纯 HTTP 取页 + 列表解析。
 *
 * 为什么不再用浏览器抓列表：列表页是服务端渲染的普通 HTML，实测
 *   /archives/page/1/ 296 条 1014ms、/category/<x>/ 35 条 529ms，
 * 条数与浏览器渲染结果完全一致（浏览器每页要 goto + 固定等待 + 滚动轮询）。
 * 详情页仍交给 refetch-images.mjs（浏览器），正文/播放地址依赖脚本。
 *
 * 浏览器兜底：站点对纯 HTTP 返回 Cloudflare 挑战时，用 CRAWLER=browser 让无头 Chrome 取回
 * 渲染后的 HTML/XML 原文（lib/browser-fetch.mjs），解析仍用本文件这套函数；旧的 *.browser.mjs 不再接线。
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
  let target = url;
  let cookie = '';
  let lastStatus = 0;
  for (let attempt = 0; attempt < 8; attempt++) {
    const headers = {
      'User-Agent': UA,
      'Accept': 'text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8',
      'Accept-Language': 'zh-CN,zh;q=0.9',
    };
    if (referer) headers.Referer = referer;
    if (cookie) headers.Cookie = cookie;
    const res = await fetch(target, { headers, redirect: 'follow', signal: AbortSignal.timeout(timeoutMs) });
    const text = await res.text();
    if (res.ok) return text;
    lastStatus = res.status;
    // 源站前面挂了 JS proof-of-work 挑战（HTTP 403，1566 字节脚本）：
    // 找 c，算 sha256(c + ':' + n) 十六进制前 3 位为 000，再带 Cookie mdv=n 请求当前落地主机。
    // 重定向可能落到新主机并再发一次挑战，所以目标设成 res.url 后循环。
    const c = (text.match(/var c="([0-9a-f]+)"/) || [])[1];
    if (res.status === 403 && c && /sha256\(c\+":"\+n\)/.test(text)) {
      let n = 0;
      for (; n < 50000000; n++) {
        const h = crypto.createHash('sha256').update(c + ':' + n).digest();
        if (h[0] === 0 && (h[1] & 0xf0) === 0) break;
      }
      if (n >= 50000000) throw new Error('挑战求解失败 ' + url);
      cookie = 'mdv=' + n;
      target = res.url || target;
      continue;
    }
    throw new Error('HTTP ' + res.status + ' ' + url);
  }
  throw new Error('HTTP ' + lastStatus + ' ' + url + '（挑战重试次数用尽）');
}

/** 取标签里的属性（不依赖属性顺序）；HTML 实体已还原 */
function tagAttr(tag, name) {
  const m = String(tag || '').match(new RegExp('\\b' + name + '\\s*=\\s*("[^"]*"|\'[^\']*\')', 'i'));
  return m ? decodeEntities(m[1].slice(1, -1)).trim() : '';
}

/**
 * 取详情页正文块的 HTML（第一个 div.post-content，按下标配平 div 截断）。
 * 页尾还有一个广告用的 div.post-content，不能把整页交给图片抽取。
 */
export function extractPostContentHtml(html) {
  const s = String(html || '');
  const open = /<div\b[^>]*class\s*=\s*["'][^"']*\bpost-content\b[^"']*["'][^>]*>/i.exec(s);
  if (!open) return '';
  const start = open.index;
  let depth = 1;
  const tag = /<div\b[^>]*>|<\/div\s*>/gi;
  tag.lastIndex = start + open[0].length;
  let m;
  while ((m = tag.exec(s))) {
    if (m[0][1] === '/') depth--; else if (!/\/\s*>$/.test(m[0])) depth++;
    if (depth === 0) return s.slice(start, m.index + m[0].length);
  }
  return s.slice(start);
}

/**
 * 从正文 HTML 抽图：优先内联 data URI；否则取真实地址（z-image-loader-url 等），
 * 忽略 blob: 与 /usr/plugins/tbxw/zw.png 这类占位图。返回 [{ kind: 'inline', src } | { kind: 'remote', url }]。
 */
export function extractContentImages(html) {
  const out = [];
  const box = /<div\b[^>]*class\s*=\s*["'][^"']*\bpost-content\b/i.test(String(html || ''))
    ? extractPostContentHtml(html)
    : String(html || '');
  for (const m of box.matchAll(/<img\b[^>]*>/gi)) {
    const tag = m[0];
    const src = tagAttr(tag, 'src');
    if (/^data:image\//i.test(src) && src.length > 2000) {
      out.push({ kind: 'inline', src });
      continue;
    }
    let url = '';
    for (const name of ['z-image-loader-url', 'data-src', 'data-original', 'data-lazy-src', 'src']) {
      const v = tagAttr(tag, name);
      if (/^https?:\/\//i.test(v) && !/\/usr\//i.test(v)) { url = v; break; }
    }
    if (url) out.push({ kind: 'remote', url });
  }
  return out;
}

/** 详情页编辑封面：<meta itemprop="image" content="...">（og:image 是静态 social.jpg，不能用） */
export function extractDetailCover(html) {
  for (const m of String(html || '').matchAll(/<meta\b[^>]*>/gi)) {
    const tag = m[0];
    if (!/itemprop\s*=\s*["'](?:image|thumbnailUrl)["']/i.test(tag)) continue;
    const content = tagAttr(tag, 'content');
    if (/^https?:\/\//i.test(content) && !/social\.jpg/i.test(content) && !/\/usr\//i.test(content)) return content;
  }
  return '';
}

/** 老帖的 meta 封面被源站写成了坏 URL（https://pic.utukdp.cn/jpeg;base64,<jpeg base64>）：直接从 base64 段解码。 */
export function extractDetailCoverInline(html) {
  for (const m of String(html || '').matchAll(/<meta\b[^>]*>/gi)) {
    const tag = m[0];
    if (!/itemprop\s*=\s*["'](?:image|thumbnailUrl)["']/i.test(tag)) continue;
    const content = tagAttr(tag, 'content');
    const idx = content.indexOf('base64,');
    if (idx < 0) continue;
    try {
      const buf = Buffer.from(content.slice(idx + 7).replace(/\s+/g, ''), 'base64');
      if (buf.length > 2000 && sniffImage(buf)) return buf;
    } catch { /* 继续找下一个 meta */ }
  }
  return null;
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
    // 源站列表封面改成了懒加载：真实地址在 z-bg-loader-url（DOM src 是 blob: 占位），
    // 卡片里还有 meta itemprop=image/thumbnailUrl；旧模板的 loadBannerDirect 留作兜底。
    const bg = block.match(/z-bg-loader-url="([^"]+)"/);
    let metaImg = '';
    for (const mm of block.matchAll(/<meta\b[^>]*>/gi)) {
      if (/itemprop="(?:image|thumbnailUrl)"/i.test(mm[0])) { metaImg = tagAttr(mm[0], 'content'); if (metaImg) break; }
    }
    const oldCover = block.match(/loadBannerDirect\('([^']+)'/);
    let coverUrl = decodeEntities((bg && bg[1]) || metaImg || (oldCover && oldCover[1]) || '').trim();
    if (!/^https?:\/\//i.test(coverUrl)) coverUrl = '';
    out.push({
      id,
      title: htmlToText(h2 ? h2[1] : '').slice(0, 300),
      date: isoToCnDate(dateIso ? dateIso[1] : ''),
      category,
      coverUrl,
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

export async function downloadCover(url, destFile, { timeoutMs = 30000, tries = 3, minBytes = 5000, referer = 'https://brief.srxsdxui.cc/' } = {}) {
  let lastErr = 'cover fail';
  for (let i = 1; i <= tries; i++) {
    try {
      const headers = { 'User-Agent': UA };
      if (referer) headers.Referer = referer;
      const res = await fetch(url, { headers, redirect: 'follow', signal: AbortSignal.timeout(timeoutMs) });
      if (!res.ok) throw new Error('HTTP ' + res.status);
      const buf = toImage(Buffer.from(await res.arrayBuffer()));
      if (buf.length <= minBytes) return { bytes: buf.length, written: false, format: sniffImage(buf) };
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
