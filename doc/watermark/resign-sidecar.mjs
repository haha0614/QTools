import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import { execFile, execFileSync, spawn } from 'node:child_process';
import { chromium } from 'playwright-core';
import { sqlAsync } from '../lib/db.mjs';
import { fetchText } from './lib/collect.mjs';

// ---- 运行状态遥测（GET /status 和管理端「运行状态」页读这里）----
// 只记录最近若干条与当前任务，不落库、不改变任何队列行为。
const telemetry = {
  detail: { current: null, last: null, recent: [], done: 0, failed: 0 },
  drain: { running: false, current: null, last: null, recent: [], batches: 0, okTotal: 0 },
  download: { current: null, last: null, recent: [] },
  resign: { inflight: [], last: null, recent: [] },
  refresh: { running: false, lastStartAt: 0, lastEndAt: 0, lastOk: null, lastMessage: '', durationMs: 0, lastQuick: null },
  rss: { running: false, lastStartAt: 0, lastEndAt: 0, lastOk: null, lastSummary: '', lastIds: [], durationMs: 0 },
  ratios: { running: false, lastAt: 0, lastId: null, everyMinutes: 2 },
  chromeSweep: { lastAt: 0, everyMinutes: 10 },
};
function pushRecent(list, item, max = 12) {
  list.unshift(item);
  if (list.length > max) list.length = max;
}
function errText(e, max = 160) {
  return String((e && e.message) || e || '').slice(0, max);
}
/** 从归档页 URL 里取源站帖子编号（/archives/<source_id>/），用来给重签记录反查标题与封面。 */
function sidFromUrl(url) {
  const m = /\/archives\/(\d+)/.exec(String(url || ''));
  return m ? m[1] : '';
}

// 重签 sidecar：源站详情页的播放器配置 JSON 直接写在 HTML 里，普通 HTTP 请求
// 经 collect.fetchText 解掉 403 PoW 挑战即可拿到（典型 0.3~1.5s）；
// HTTP 取不到时才回退真浏览器渲染。后端播放列表失效时同步 POST 过来，
// 拿回新的签名地址并立刻重试。
const PORT = Number(process.env.SIDECAR_PORT || 8765);
const exe = ['C:/Program Files/Google/Chrome/Application/chrome.exe','C:/Program Files (x86)/Google/Chrome/Application/chrome.exe'].find((p) => { try { return fs.existsSync(p); } catch { return false; } });

let browser = null;
// 只有浏览器回退路径需要串行（一个实例同时开太多标签会互相拖慢/被风控）；
// 纯 HTTP 重签可并发，不再排全局队。
let browserQueue = Promise.resolve();

async function getBrowser() {
  if (browser && browser.isConnected()) return browser;
  browser = await chromium.launch({ executablePath: exe, headless: true, args: ['--mute-audio','--disable-blink-features=AutomationControlled'] });
  return browser;
}

/**
 * 跑一个子脚本，超时连整个进程树一起杀。
 * Windows 上 execFile 自带的 timeout 只 kill 直接子进程，Playwright 拉起的 Chrome 是孙进程，
 * 杀不到就成了「父进程已消失」的孤儿，继续渲染页面吃满一个核（2026-12-21 实测漏了 9 套、26 CPU 小时）。
 * 这里改用 spawn + taskkill /T /F，超时保证整棵树一起走。
 */
function runNodeScript(scriptRel, envExtra, timeoutMs, label) {
  return new Promise((resolve, reject) => {
    const scriptPath = new URL(scriptRel, import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1');
    const cwd = new URL('.', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1');
    const child = spawn(process.execPath, [scriptPath], {
      cwd,
      windowsHide: true,
      env: { ...process.env, HEADLESS: '1', ...(envExtra || {}) },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    let out = '';
    child.stdout.setEncoding('utf8');
    child.stdout.on('data', (d) => { out += d; });
    child.stderr.setEncoding('utf8');
    child.stderr.on('data', (d) => { out += d; });
    let timedOut = false;
    const timer = setTimeout(() => {
      timedOut = true;
      try { execFileSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { windowsHide: true, stdio: 'ignore' }); } catch {}
    }, timeoutMs);
    child.on('error', (e) => { clearTimeout(timer); reject(e); });
    child.on('close', (code) => {
      clearTimeout(timer);
      if (timedOut) return reject(new Error(`${label} timeout ${Math.round(timeoutMs / 60000)}min（进程树已杀）`));
      if (code === 0) return resolve(out);
      reject(new Error(`${label} exit ${code}${out ? ' :: ' + out.trim().split('\n').slice(-1)[0].slice(0, 160) : ''}`));
    });
  });
}

/**
 * 兜底清扫：杀掉「带 playwright profile 且父进程已消失」的 Chrome。
 * 只认父进程存活判断，不动正在干活的实例（它们的父 node 还活着）。
 */
function sweepOrphanChrome() {
  telemetry.chromeSweep.lastAt = Date.now();
  const ps = [
    '$alive=@{};',
    'Get-Process -EA SilentlyContinue | ForEach-Object { $alive[$_.Id]=1 };',
    'Get-CimInstance Win32_Process -Filter "Name=\'chrome.exe\'" -EA SilentlyContinue |',
    'Where-Object { $_.CommandLine -match \'playwright_chromiumdev_profile\' -and -not $alive.ContainsKey([int]$_.ParentProcessId) } |',
    'ForEach-Object { try { Stop-Process -Id $_.ProcessId -Force -EA Stop } catch {} }',
  ].join(' ');
  try {
    execFile('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command', ps], { windowsHide: true, timeout: 60000 }, (err) => {
      if (err) console.log(new Date().toISOString(), 'sweepOrphanChrome err', String(err.message || err).slice(0, 120));
    });
  } catch {}
}
sweepOrphanChrome();
setInterval(sweepOrphanChrome, 10 * 60 * 1000).unref();

/** 取页面配置里第一个 m3u8（斜杠被转义成 \/，按 charCode 走） */
function pickM3u8(src) {
  const k = src.indexOf('m3u8');
  if (k < 0) return '';
  const q = String.fromCharCode(34);
  const startKey = src.lastIndexOf(q + 'url' + q + ':', k);
  if (startKey < 0) return '';
  let j = startKey + 7;
  let out = '';
  while (j < src.length && src.charCodeAt(j) !== 34) {
    const c = src.charCodeAt(j);
    if (c === 92 && j + 1 < src.length) { j++; out += src[j]; } else { out += src[j]; }
    j++;
  }
  return out.indexOf('m3u8') >= 0 ? out : '';
}

/**
 * 重签：返回页面上的全部视频地址（一条帖子可能有多段视频）。
 * 只返回第一条会让"第 2 段视频过期"时被错播成第 1 段，所以这里给出完整数组。
 */
// 重签结果缓存：有效期跟 URL 里的 auth_key 走（auth_key=<ts>-...，过期时间 = ts + CDN 配置的 TTL）。
// 实测 60.6 分钟仍 200、166.7 分钟已 400（CDN 不公开精确 TTL）：默认按保守的 3600s 算，再留 180s 余量（约 57 分钟）；
// 确认实际 TTL 更长时可用 RESIGN_AUTH_TTL_SEC 调整。只有拿不到 auth_key 时才退回旧的 90 秒短缓存。
const resignCache = new Map();
const RESIGN_CACHE_MS = Number(process.env.RESIGN_CACHE_MS || 90000);
const RESIGN_AUTH_TTL_SEC = Number(process.env.RESIGN_AUTH_TTL_SEC || 3600);
const RESIGN_CACHE_MARGIN_SEC = Number(process.env.RESIGN_CACHE_MARGIN_SEC || 180);
const RESIGN_CACHE_MAX = Number(process.env.RESIGN_CACHE_MAX || 2000);
const AUTH_KEY_RE = /[?&]auth_key=(\d{9,12})-/g;

/** 一组地址里最早的 auth_key 签发时间（秒）；没有则 0 */
function authKeyTs(urls) {
  let min = 0;
  for (const u of urls || []) {
    AUTH_KEY_RE.lastIndex = 0;
    let m;
    while ((m = AUTH_KEY_RE.exec(String(u))) !== null) {
      const ts = Number(m[1]);
      if (ts > 0 && (!min || ts < min)) min = ts;
    }
  }
  return min;
}

/** 缓存到期时间：优先按 auth_key 到期减余量；没有签名则退回短缓存 */
function cacheExpireAt(urls) {
  const now = Date.now();
  const ts = authKeyTs(urls);
  if (ts > 0) return (ts + RESIGN_AUTH_TTL_SEC) * 1000 - RESIGN_CACHE_MARGIN_SEC * 1000;
  return now + RESIGN_CACHE_MS;
}

function cacheHit(url) {
  const hit = resignCache.get(url);
  return hit && Date.now() < hit.expiresAt ? hit : null;
}

// 同一个 URL 的并发请求合并成一次真实重签（single-flight）：
// 前端重试会连发好几次，若每次都真实重签，队列会越排越长（实测第 2 次 30 秒）。
const resignInflight = new Map();

async function resign(url) {
  const hit = cacheHit(url);
  if (hit) return hit.urls;
  const running = resignInflight.get(url);
  if (running) return running;
  const task = (async () => {
    const urls = await resignFresh(url);
    if (urls && urls.length) {
      resignCache.set(url, { urls, at: Date.now(), expiresAt: cacheExpireAt(urls) });
      if (resignCache.size > RESIGN_CACHE_MAX) {
        const now = Date.now();
        for (const [k, v] of resignCache) if (now >= v.expiresAt) resignCache.delete(k);
        while (resignCache.size > RESIGN_CACHE_MAX) {
          const first = resignCache.keys().next().value;
          if (first === undefined) break;
          resignCache.delete(first);
        }
      }
    }
    return urls;
  })();
  resignInflight.set(url, task);
  try {
    return await task;
  } finally {
    resignInflight.delete(url);
  }
}

// 复用同一个 context：每次 newContext 都要重新建一次隔离环境（几百毫秒，
// 且会让 Cloudflare 更警惕）。同时在路由层拦掉图片/字体/样式/媒体 ——
// 我们只需要播放器配置那段 JSON，这些资源一个都不用下载。
let resignCtx = null;
async function getResignContext(b) {
  if (resignCtx) return resignCtx;
  const ctx = await b.newContext({ viewport: { width: 1200, height: 800 } });
  try {
    await ctx.route('**/*', (route) => {
      const t = route.request().resourceType();
      if (t === 'image' || t === 'font' || t === 'stylesheet' || t === 'media') {
        return route.abort().catch(() => {});
      }
      return route.continue().catch(() => {});
    });
  } catch (e) { /* 老版本 playwright 不支持 route 时忽略 */ }
  resignCtx = ctx;
  return ctx;
}

const RESIGN_HTTP_TIMEOUT_MS = Number(process.env.RESIGN_HTTP_TIMEOUT_MS || 10000);

/**
 * 纯 HTTP 快路径：详情页是服务端渲染，播放器配置 JSON 就在 HTML 里。
 * 403 PoW 挑战由 collect.fetchText 处理，不占用 Chrome；实测多段帖也能一次拿全。
 * 任何失败都只意味着回退浏览器，不直接判重签失败。
 */
async function resignFresh(url) {
  let why = '';
  try {
    const html = await fetchText(url, { timeoutMs: RESIGN_HTTP_TIMEOUT_MS });
    const urls = pickAllM3u8(html);
    if (urls.length) return urls;
    why = 'HTTP 页面无 m3u8';
  } catch (e) {
    why = String((e && e.message) || e).slice(0, 100);
  }
  console.log(new Date().toISOString(), 'resign 回退浏览器', url.slice(-24), why);
  const task = browserQueue.then(() => resignWithBrowser(url));
  browserQueue = task.catch(() => {});
  return task;
}

async function resignWithBrowser(url) {
  const b = await getBrowser();
  const ctx = await getResignContext(b);
  const p = await ctx.newPage();
  // 播放器配置在服务端渲染的 HTML 里；挑战页写 cookie 后会自己 reload，
  // 页面的 DOM 跑完脚本后配置可能已被改写，所以同时从文档响应体里取原文。
  let sniffed = [];
  p.on('response', (r) => {
    if (r.request().resourceType() !== 'document') return;
    r.text().then((text) => {
      const u = pickAllM3u8(text);
      if (u.length) sniffed = u;
    }).catch(() => {});
  });
  try {
    const resp = await p.goto(url, { waitUntil: 'domcontentloaded', timeout: 30000 });
    // 取响应体只是快路径：跨文档导航/响应体已被丢弃时 resp.text() 会抛
    // Protocol error (Network.getResponseBody)，不能让它把整次重签打成 502。
    let raw = '';
    try { raw = (resp && (await resp.text())) || ''; } catch (e) { raw = ''; }
    let urls = pickAllM3u8(raw);
    // 403 挑战页（<title>Loading</title> + PoW 脚本）里没有播放器配置，脚本写 cookie 后自己 reload；
    // 等 reload 完成再读 DOM。真实页面的内联脚本里也有 `var c=`，挑战只能按特征串识别；
    // 页面已稳定（连续 3 次 DOM 不变）仍无 m3u8 才收手，避免加载中的页面被误判。
    let prevDom = '';
    let stable = 0;
    for (let i = 0; i < 20 && !urls.length; i++) {
      if (sniffed.length) { urls = sniffed; break; }
      const dom = await p.content().catch(() => '');
      if (dom) {
        urls = pickAllM3u8(dom);
        if (urls.length) break;
        const challenge = /var c="[0-9a-f]+"/.test(dom);
        if (!challenge && dom === prevDom) {
          if (++stable >= 3) break;
        } else {
          stable = 0;
        }
        prevDom = dom;
      }
      await p.waitForTimeout(500);
    }
    return urls;
  } finally {
    await p.close().catch(() => {});
  }
}

/** 抽出页面上所有 "video":{…"url":"…m3u8…"}（排除 video_h265 与广告位） */
function pickAllM3u8(html) {
  const out = [];
  // 只认键名恰好是 video 的那一块；video_h265 / 其它推荐位不会被匹配到
  const re = /"video"\s*:\s*\{[^{}]*?"url"\s*:\s*"([^"]+?m3u8[^"]*)"/g;
  let m;
  while ((m = re.exec(html)) !== null) {
    const url = m[1].replace(/\\\//g, '/');
    if (!out.includes(url)) out.push(url);
  }
  // 上限只是防「匹配到推荐位/其它帖」的保险，别当成业务规则：
  // 源站多集帖实测 12 条（2021-12 那期），原来写死 10 会把第 11、12 集直接截掉
  return out.slice(0, 50);
}

// ---- 定时拉最新 ----
// 源站随时在更新，库必须自己追：归档页(全量历史) + 分类页(最新/置顶) 各抓第一层，再给最新几条补详情。
// 2026-12-12：列表页已改纯 HTTP（归档 2 页 586 条约 5 秒，旧浏览器实现约 6 分钟），
// 新帖的即时性交给 RSS 增量探测（RSS_POLL_MINUTES，默认 2 分钟），全量轮因此放宽到 30 分钟。
const REFRESH_MINUTES = Number(process.env.REFRESH_MINUTES || 30);
const RSS_POLL_MINUTES = Number(process.env.RSS_POLL_MINUTES || 2);
let refreshing = false;

/** 库里的主域名：换域名后这里会跟着变，子进程继承 BASE 就不用手改脚本 */
// 带 TTL：sidecar 是常驻进程，源站换域名后缓存永远不刷新就会一直用死主机。
let cachedBase = '';
let cachedBaseAt = 0;
const BASE_TTL_MS = Number(process.env.SOURCE_BASE_TTL_MS || 600000);
async function sourceBase() {
  if (cachedBase && Date.now() - cachedBaseAt < BASE_TTL_MS) return cachedBase;
  try {
    const h = await sqlOne("select substring_index(substring_index(url,'//',-1),'/',1) from tool_web_post group by 1 order by count(*) desc limit 1;");
    if (h) {
      cachedBase = 'https://' + String(h).trim();
      cachedBaseAt = Date.now();
    }
  } catch (e) { /* 查不到就用脚本里的默认值 */ }
  return cachedBase;
}

/**
 * 把文章页地址换到库里当前主域名（只换主机，路径不动）。
 *
 * 源站域名轮换后，老行 url 里的主机就死了：真浏览器 goto 只会
 * ERR_CONNECTION_TIMED_OUT（实测 able.akmevtunk.cc 连不上、abcarrier.nfuwinwd.cc 200），
 * 于是重签永远失败、播放一直 502。历次轮换漏迁的旧主机只占几十行，
 * 靠 sync-source-host.mjs 追不到，这里兜一层。
 */
async function livePageUrl(url) {
  if (!url) return url;
  const base = await sourceBase();
  if (!base) return url;
  try {
    const u = new URL(url);
    const live = new URL(base);
    if (u.host === live.host) return url;
    console.log(new Date().toISOString(), '主机已换', u.host, '->', live.host, u.pathname);
    return live.origin + u.pathname + u.search;
  } catch (e) {
    return url;
  }
}

/**
 * 每轮刷新前先确认源站主机还活着。
 *
 * 源站域名轮换后，库里 url 全指向死域名 → 重签超时 → 播放全 502。
 * sync-source-host.mjs 自己做健康检查（活着就什么都不做），只有真换域名才备份 + 迁移；
 * 迁移完成就清掉 cachedBase，后面的 sourceBase() 会重新读库里的新主机。
 */
async function syncSourceHost() {
  try {
    const out = await new Promise((resolve, reject) => {
      execFile(process.execPath, [new URL('./sync-source-host.mjs', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1')], {
        cwd: new URL('.', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1'),
        windowsHide: true,
        env: {
          ...process.env,
        },
        encoding: 'utf8',
        maxBuffer: 1 << 24,
        timeout: 5 * 60 * 1000,
      }, (err, stdout) => (err ? reject(err) : resolve(stdout || '')));
    });
    const last = out.trim().split('\n').filter(Boolean).pop() || '';
    console.log(new Date().toISOString(), 'host sync', last.slice(0, 150));
    if (/迁移完成/.test(last)) {
      cachedBase = '';
      console.log(new Date().toISOString(), 'host sync 已换域名，本轮刷新使用新主机');
    }
  } catch (e) {
    // 退出码 2 = 发现不到新主机（需人工）；不是致命错误，刷新照常进行
    const raw = String((e && e.stdout) || (e && e.message) || e).trim();
    const last = raw.split('\n').filter(Boolean).pop() || '';
    console.log(new Date().toISOString(), 'host sync skip', last.slice(0, 150));
  }
}

async function runRefresh(quick) {
  if (refreshing) return;
  refreshing = true;
  const r0 = Date.now();
  telemetry.refresh = { ...telemetry.refresh, running: true, lastStartAt: r0, lastQuick: !!quick };
  await syncSourceHost();
  const script = quick ? './refresh-quick.mjs' : './refresh-latest.mjs';
  // 从库里主域名推基址，换域名后子进程自动跟上（脚本里的默认值只是兜底）
  const base = await sourceBase();
  try {
    // 异步：同步版本会把整个 sidecar 卡住几分钟（重签/预取全部无响应）
    // DETAIL_N=0：refresh-latest 的详情阶段与后台 detail drain 抢浏览器（源站有 Cloudflare，并发只会互相拖慢），
    // 实测该阶段 spawnSync 撞 10 分钟 timeout 28 次、成功 0 次；补详情统一由后台 drain 串行做。
    // 走 runNodeScript：超时连 Chrome 进程树一起杀，不再漏孤儿。
    // CRAWLER=browser：列表/归档页纯 HTTP 已被 Cloudflare 挑战挡死（403），改由无头 Chrome 取回 HTML 再走同一套解析。
    const out = await runNodeScript(script, { DETAIL_N: '0', CRAWLER: process.env.CRAWLER || 'browser', ...(base ? { BASE: base } : {}) }, 15 * 60 * 1000, 'refresh');
    const tail = out.trim().split('\n').slice(-2).join(' | ').slice(0, 240);
    console.log(new Date().toISOString(), 'refresh ok', tail);
    telemetry.refresh.lastOk = true;
    telemetry.refresh.lastMessage = tail;
  } catch (e) {
    console.log(new Date().toISOString(), 'refresh fail', String((e && e.message) || e).slice(0, 160));
    telemetry.refresh.lastOk = false;
    telemetry.refresh.lastMessage = errText(e);
  } finally {
    refreshing = false;
    telemetry.refresh.running = false;
    telemetry.refresh.lastEndAt = Date.now();
    telemetry.refresh.durationMs = Date.now() - r0;
  }
}

// ---- RSS 增量探测（分钟级）----
// /feed/ 只给最新 10 条，但一次 GET 约 1-2 秒；命中新 id 立刻插详情队列，
// 全量轮（默认 30 分钟）只负责补历史与置顶。SATURATED=1 表示 RSS 已被新帖挤出窗口
// （10 条全中），此时立刻补跑一次全量刷新，避免漏帖。
async function runRssPoll() {
  if (refreshing) return;
  const s0 = Date.now();
  telemetry.rss = { ...telemetry.rss, running: true, lastStartAt: s0 };
  const base = await sourceBase();
  try {
    const out = await new Promise((resolve, reject) => {
      execFile(process.execPath, [new URL('./rss-poll.mjs', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1')], {
        cwd: new URL('.', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1'),
        windowsHide: true,
        env: { ...process.env, HEADLESS: '1', CRAWLER: process.env.CRAWLER || 'browser', ...(base ? { BASE: base } : {}) },
        encoding: 'utf8',
        maxBuffer: 1 << 22,
        timeout: 90 * 1000,
      }, (err, stdout) => (err ? reject(err) : resolve(stdout || '')));
    });
    const lines = out.split('\n').map((s) => s.trim());
    const summary = lines.find((s) => s.startsWith('rss items')) || 'rss items ?';
    // ROWIDS = 本站主键（队列按它排空）；NEW 是源站 id，只作兜底 —— 两者混用会去抓错行
    const line = lines.find((s) => s.startsWith('ROWIDS=')) || lines.find((s) => s.startsWith('NEW=')) || 'NEW=';
    const ids = line.slice(line.indexOf('=') + 1).split(',').map((s) => Number(s.trim())).filter((n) => n > 0);
    console.log(new Date().toISOString(), 'rss poll |', summary, '| rowids', ids.join(',') || '-');
    if (ids.length) {
      const added = enqueueDetail(ids, 'bg');
      console.log(new Date().toISOString(), 'rss new', ids.length, 'queued', added);
    }
    telemetry.rss.lastOk = true;
    telemetry.rss.lastSummary = summary.slice(0, 160);
    telemetry.rss.lastIds = ids.slice(0, 50);
    if (out.includes('SATURATED=1')) {
      console.log(new Date().toISOString(), 'rss saturated -> full refresh');
      runRefresh(false);
    }
  } catch (e) {
    console.log(new Date().toISOString(), 'rss fail', String((e && e.message) || e).slice(0, 160));
    telemetry.rss.lastOk = false;
    telemetry.rss.lastSummary = errText(e);
    telemetry.rss.lastIds = [];
  } finally {
    telemetry.rss.running = false;
    telemetry.rss.lastEndAt = Date.now();
    telemetry.rss.durationMs = Date.now() - s0;
  }
}

if (REFRESH_MINUTES > 0) {
  setTimeout(() => runRefresh(false), 30 * 1000);
  setInterval(() => runRefresh(false), REFRESH_MINUTES * 60 * 1000);
  console.log('auto refresh every ' + REFRESH_MINUTES + ' min');
}

if (RSS_POLL_MINUTES > 0) {
  setTimeout(() => runRssPoll(), 60 * 1000);
  setInterval(() => runRssPoll(), RSS_POLL_MINUTES * 60 * 1000);
  console.log('rss poll every ' + RSS_POLL_MINUTES + ' min');
}

// ---- 详情抓取队列（P0 点开插队 / P1 当前可见页）----
// 并发固定 1：源站有 Cloudflare，多开会互相拖慢甚至被拦。
// 复用 refetch-images.mjs（SID=<id>），它已经把正文/图集/播放地址/分类/真实日期/封面兜底都做完了。
const DETAIL_MIN_GAP_MS = Number(process.env.DETAIL_MIN_GAP_MS || 2500);
const DETAIL_QUEUE_MAX = Number(process.env.DETAIL_QUEUE_MAX || 200);
let detailQueue = [];
let working = false;
let lastWorkAt = 0;
// 详情队列优先级：open(用户点开) > view(当前页预取) > backfill(图文顺序回填，见 feedOrderBackfill) > bg(后台补齐)
const detailRank = (p) => (p === 'open' ? 0 : p === 'view' ? 1 : p === 'backfill' ? 2 : 3);

function enqueueDetail(ids, priority) {
  const prio = priority === 'open' || priority === 'bg' || priority === 'backfill' ? priority : 'view';
  let added = 0;
  for (const id of ids) {
    const n = Number(id);
    if (!Number.isFinite(n) || n <= 0) continue;
    const existing = detailQueue.findIndex((q) => q.id === n);
    if (existing >= 0) {
      // 已在队列里：只升级优先级（backfill/bg → view → open），不重复排队
      const cur = detailQueue[existing].priority;
      if (detailRank(prio) < detailRank(cur)) detailQueue[existing].priority = prio;
      continue;
    }
    detailQueue.push({ id: n, priority: prio, at: Date.now() });
    added += 1;
  }
  // 只保留最新的最近 200 条预取，避免快速翻页把队列塞满历史页；回填窗口很小，不参与淘汰
  if (detailQueue.length > DETAIL_QUEUE_MAX) {
    const openOnes = detailQueue.filter((q) => q.priority === 'open');
    const backfills = detailQueue.filter((q) => q.priority === 'backfill');
    const others = detailQueue.filter((q) => q.priority !== 'open' && q.priority !== 'backfill');
    const room = Math.max(0, DETAIL_QUEUE_MAX - openOnes.length - backfills.length);
    detailQueue = openOnes.concat(backfills, others.slice(-room));
  }
  // 必须下一轮再跑：pumpDetail 里的取数会阻塞事件循环十几秒，
  // 同步调用会把"已入队"的响应也堵住，客户端直接超时。
  setImmediate(() => {
    try { pumpDetail(); } catch (e) { console.log('pump error', String((e && e.stack) || e).slice(0, 300)); }
  });
  return added;
}

async function pumpDetail() {
  if (working) return;
  working = true;
  try {
    while (detailQueue.length) {
      const gap = DETAIL_MIN_GAP_MS - (Date.now() - lastWorkAt);
      if (gap > 0) await new Promise((r) => setTimeout(r, gap));
      detailQueue.sort((a, b) => (detailRank(a.priority) - detailRank(b.priority)) || (a.at - b.at));
      const job = detailQueue.shift();
      lastWorkAt = Date.now();
      const j0 = Date.now();
      telemetry.detail.current = { id: job.id, priority: job.priority, startedAt: j0, elapsedMs: 0 };
      let rec = null;
      try {
        // 异步执行：同步的 execFileSync 会把整个 sidecar（含重签接口）卡住十几秒
        // 走 runNodeScript：超时连 Chrome 进程树一起杀
        const out = await runNodeScript('./refetch-images.mjs', {
          ROWID: String(job.id),
          // 只有后台补齐(bg)跳图片；用户点开(open)和当前页预取(view)仍抓图，
          // 保证"看得到的那几条"永远是完整的
          SKIP_IMAGES: job.priority === 'bg' ? '1' : '0',
        }, 3 * 60 * 1000, 'detail');
        const lastLine = out.trim().split('\n').slice(-1)[0] || '';
        console.log(new Date().toISOString(), 'detail', job.id, job.priority, lastLine);
        rec = { id: job.id, priority: job.priority, ok: true, at: Date.now(), ms: Date.now() - j0, message: lastLine.slice(0, 200) };
        telemetry.detail.done += 1;
      } catch (e) {
        console.log(new Date().toISOString(), 'detail fail', job.id, String((e && e.message) || e).slice(0, 120));
        rec = { id: job.id, priority: job.priority, ok: false, at: Date.now(), ms: Date.now() - j0, message: errText(e) };
        telemetry.detail.failed += 1;
      }
      telemetry.detail.current = null;
      telemetry.detail.last = rec;
      pushRecent(telemetry.detail.recent, rec);
      // 图文顺序回填：这一条结束后更新 refetch-order.json（成功出列，失败最多重试 REFETCH_ORDER_TRIES 次）
      if (job.priority === 'backfill') {
        try { onOrderJobDone(job.id, rec.ok); } catch (e) { console.log('order state error', errText(e)); }
      }
    }
  } finally {
    working = false;
  }
}

// ---- 全天候后台补详情 ----
// 目的：源站归档页不给年份，只有详情页有真实发布时间；后台按"未抓/未补时间"的条目慢速补齐。
// 速率沿用 DETAIL_MIN_GAP_MS（默认 5 秒/条 ≈ 1.7 万条/天）；用户点开或翻页时 P0/P1 永远插到前面。
const BG_ENABLED = process.env.BG_BACKFILL !== '0';
const BG_BATCH = Number(process.env.BG_BATCH || 5);
const BG_INTERVAL_MS = Number(process.env.BG_INTERVAL_MS || 20000);
const BG_QUEUE_LIMIT = Number(process.env.BG_QUEUE_LIMIT || 6);
const bgTried = new Set();

function queryIds(query) {
  return sqlAsync(query, { maxBuffer: 1 << 24 })
    .then((s) => String(s || '').trim().split('\n').filter(Boolean).map((x) => Number(x.trim())).filter((n) => n > 0))
    .catch(() => []);
}

// 有待处理的重签（= 用户正在等播放）时，后台补详情让路，避免和用户抢源站
let pendingResigns = 0;

async function bgTick() {
  if (pendingResigns > 0) return;
  // 原来这里有一句 if (refreshing) return：refresh 每 20 分钟一轮、每轮跑 12~25 分钟，
  // 于是后台队列几乎永远进不来（实测 11.5 小时只完成 6 条）。排队本身不耗资源，
  // 真正的串行在 pumpDetail 里，所以这里不再拦。
  if (detailQueue.filter((q) => q.priority === 'bg').length >= BG_QUEUE_LIMIT) return;
  const dead = readDead();
  const deadSkip = dead.size ? ' and id not in (' + [...dead].join(',') + ')' : '';
  const ids = await queryIds(
    // tags is null：详情抓过但标签没抽过的老数据也要补一遍（标签是筛选/黑名单的依据）
    // content_text 的空串是「抓过、但这帖本来就没有正文」的完成标记，不再当缺失去重抓（否则永远排在队首）
    "select id from tool_web_post where (published_full is null or content_text is null or tags is null)"
    + deadSkip + ' order by cast(source_id as unsigned) desc limit ' + (BG_BATCH + bgTried.size));
  const pick = ids.filter((id) => !bgTried.has(id)).slice(0, BG_BATCH);
  if (!pick.length) return;
  for (const id of pick) bgTried.add(id);
  enqueueDetail(pick, 'bg');
  console.log(new Date().toISOString(), 'bg enqueue', pick.join(','));
}

if (BG_ENABLED) {
  setTimeout(ratioTick, 60 * 1000);
  setInterval(ratioTick, 120 * 1000);
  if (process.env.DETAIL_DRAIN !== '0') {
    // 排空（每批 40 条、一次 launch）比 bgTick（每 20 秒 5 条、每条一次 launch）快 4 倍，
    // 两条路同时跑只会互相抢源站、也在队列上互相饿死，所以排空开启时 bgTick 让位。
    console.log('background detail backfill: 由 detail drain 接管');
  } else {
    setTimeout(bgTick, 5 * 1000);
    setInterval(bgTick, BG_INTERVAL_MS);
    console.log('background detail backfill on (batch ' + BG_BATCH + ' / ' + BG_INTERVAL_MS + 'ms)');
  }
}

// ---- 后台补详情「连续排空」（2026-11-21）----
// 实测口径：bgTick 每 20 秒只排 5 条，且每条一次 execFile = 一个新进程 + 新浏览器（约 2 秒），
// 加上 refresh 每 20 分钟一轮占掉 4~5 分钟，合起来只有 380 条/小时（待补 3.09 万 ≈ 3.4 天）。
// 这里换成「一次 launch 跑一批 40 条」：批内复用同一个浏览器，单条 5~7 秒 → 约 2.9 秒（实测 3 条 8.8 秒）。
// 不能靠并行提速：源站有 Cloudflare，多开会互相拖慢甚至被拦（见上方 pumpDetail 注释），
// 所以排空也只是「一个浏览器、一个页面、串行」，只是不再每行重启一次。
// 让路规则与 bgTick 一致：用户等重签 / refresh 在跑 / 前台队列没空 → 这一轮不排。
// 选行用「按 id 递增的游标」而不是 limit+offset：page 抓失败或页面本来没正文的行 content_text
// 永远是空，用不带游标的 limit 会永远卡在队头；游标保证每批都往前推进，走完一轮再从 0 开始。
// 风控闸门（宁可慢也不要被拦）：连续整批一条都没成 → 退避，累计 3 次停 30 分钟；
// 输出里出现 Cloudflare 挑战或 429/403 → 立刻停 2 小时并留日志。
const DRAIN_ENABLED = process.env.DETAIL_DRAIN !== '0';
// 40 条 × 老帖最坏 12 秒 goto + 12 秒重试 + 探活，会撞下面 pumpDetail 的 12 分钟外层超时、整批白跑；
// 24 条 × 最坏 24 秒 ≈ 10 分钟，留出余量。
const DRAIN_BATCH = Number(process.env.DETAIL_DRAIN_BATCH || 24);
const DRAIN_GAP_MS = Number(process.env.DETAIL_DRAIN_GAP_MS || 10000);
const DRAIN_BLOCK_STOP_MS = 2 * 60 * 60 * 1000;
// refresh-latest.mjs 在源站面（归档/分类/详情/精选）跑完后写这个文件，排空据此判断能否开工
const SOURCE_DONE_MARK = new URL('../../../data/refresh-source-done', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1');
// 源站已删的老帖（302 跳到宣传图）：refetch-images 会把 id 记进这个文件，排空与后台补详情跳过它们。
// 用文件而不是加列，原因见 HANDOFF §6.7：tool_web_post.published_ts 是 str_to_date 生成列，
// 表里有 published_at 脏值（'5-25'），ALTER TABLE 会整表重建、当场 ERROR 1411。
const DEAD_FILE = new URL('../../../data/detail-dead.json', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1');
const readDead = () => {
  // detail-dead.json 里是字符串 id，queryIds() 返回的是 Number —— 不统一成数字，
  // dead.has(id) 永远 false，排空会反复挑头一批死链直到超时（cursor 卡 0）。
  try { return new Set(JSON.parse(fs.readFileSync(DEAD_FILE, 'utf8')).map(Number).filter((n) => n > 0)); } catch (e) { return new Set(); }
};
let drainCursor = 0;      // 已排到哪个 id（重启归零，那一轮会重看一遍抓不动的行）
let drainUntil = 0;
let drainStrikes = 0;

// 选行条件与 bgTick 一致（正文 / 真实发布时间 / 标签 任一缺失都要补）：
// 排空接管后 bgTick 不再跑，所以这里必须覆盖它原来管的三种空洞。
// 死链在 SQL 里排除：不能取出 batch 再用 JS 滤 —— 队头若连续 24 条都是死链，
// 过滤后剩 0 条，调用方会误判「本轮没活可干」而原地空转。
const pickDrainIds = (after, dead) => {
  const skip = dead && dead.size ? ' and id not in (' + [...dead].join(',') + ')' : '';
  return queryIds(
    "select id from tool_web_post where (published_full is null or content_text is null or tags is null) and id > " + Number(after) + skip
    + ' order by id limit ' + DRAIN_BATCH);
};

async function drainOnce() {
  if (Date.now() < drainUntil) return;
  // 有一方在等源站就让路：用户重签 > 前台点开/翻页 > 定时 refresh 的「源站面」阶段。
  // refresh 的源站面 = 归档 / 分类 / 详情 / 精选（refresh-latest 在 featured 之后写标记文件），
  // 之后只剩 clean-noise / trim 这类纯库内维护，那段（实测 3~5 分钟）可以让排空同时跑。
  if (working || detailQueue.length || pendingResigns > 0) return;
  if (refreshing) {
    let doneAt = 0;
    try { doneAt = Number(fs.readFileSync(SOURCE_DONE_MARK, 'utf8').trim()) || 0; } catch (e) { doneAt = 0; }
    if (Date.now() - doneAt > 15 * 60 * 1000) return;   // 标记是上一轮留下的 → 源站面还在跑
  }
  const dead = readDead();
  let ids = await pickDrainIds(drainCursor, dead);
  let wrapped = false;
  if (!ids.length) {
    if (drainCursor === 0) {
      console.log(new Date().toISOString(), 'drain idle（正文已补全）');
      drainUntil = Date.now() + 10 * 60 * 1000;
      return;
    }
    // 一轮走完：回到开头，这一轮只为把新出现的空洞补上
    drainCursor = 0;
    wrapped = true;
    ids = await pickDrainIds(0, dead);
    if (!ids.length) {
      console.log(new Date().toISOString(), 'drain idle（正文已补全）');
      drainUntil = Date.now() + 10 * 60 * 1000;
      return;
    }
  }
  const t0 = Date.now();
  telemetry.drain.running = true;
  telemetry.drain.current = { count: ids.length, firstId: ids[0], lastId: ids[ids.length - 1], startedAt: t0, wrapped };
  let out = '';
  const finishDrain = (patch) => {
    telemetry.drain.running = false;
    telemetry.drain.current = null;
    telemetry.drain.batches += 1;
    if (Number(patch.ok) > 0) telemetry.drain.okTotal += Number(patch.ok);
    const rec = {
      at: Date.now(), secs: Math.round((Date.now() - t0) / 1000), cursor: drainCursor, wrapped,
      firstId: ids[0], lastId: ids[ids.length - 1], count: ids.length, ...patch,
    };
    telemetry.drain.last = rec;
    pushRecent(telemetry.drain.recent, rec);
  };
  try {
    out = await runNodeScript('./refetch-images.mjs', {
      IDS: ids.join(','),
      // 活帖实测 1~2 秒就返回；12 秒 + 每批封顶 5 个「打不开」足够，再长就是整批撞外层超时白跑。
      GOTO_TIMEOUT: '12000',
      EVAL_TIMEOUT: '15000',
      STALL_MS: '120000',
      // 这一档只要正文（图片由用户点开时补，和 bg 队列同口径）
      SKIP_IMAGES: '1',
    }, 12 * 60 * 1000, 'refetch-images');
  } catch (e) {
    drainStrikes += 1;
    drainUntil = Date.now() + Math.min(30 * 60 * 1000, drainStrikes * 5 * 60 * 1000);
    console.log(new Date().toISOString(), 'drain fail', String((e && e.message) || e).slice(0, 120), '| strikes', drainStrikes);
    finishDrain({ ok: 0, total: ids.length, error: errText(e, 200), strikes: drainStrikes, backoffUntil: drainUntil });
    return;
  }
  const secs = Math.round((Date.now() - t0) / 1000);
  drainCursor = ids[ids.length - 1];
  if (/Just a moment|challenge-platform|cf-challenge/i.test(out)) {
    drainUntil = Date.now() + DRAIN_BLOCK_STOP_MS;
    console.log(new Date().toISOString(), 'drain 停 2 小时：输出里出现 Cloudflare 挑战');
    finishDrain({ ok: 0, total: ids.length, error: '输出里出现 Cloudflare 挑战，停 2 小时', strikes: drainStrikes, backoffUntil: drainUntil });
    return;
  }
  const done = /done (\d+) \/ (\d+)/.exec(out);
  const ok = done ? Number(done[1]) : 0;
  const total = done ? Number(done[2]) : 0;
  if (!ok && total) {
    drainStrikes += 1;
    drainUntil = Date.now() + (drainStrikes >= 3 ? 30 * 60 * 1000 : drainStrikes * 5 * 60 * 1000);
    console.log(new Date().toISOString(), 'drain 空跑 ok 0/' + total, '| cursor', drainCursor, '| strikes', drainStrikes);
    finishDrain({ ok, total, error: '整批 0 条成功（空跑）', strikes: drainStrikes, backoffUntil: drainUntil });
    return;
  }
  drainStrikes = 0;
  console.log(new Date().toISOString(), 'drain ok ' + ok + '/' + total, '|', secs + 's', '| cursor', drainCursor, wrapped ? '| 新一轮' : '');
  finishDrain({ ok, total, error: null, strikes: 0, backoffUntil: 0 });
}

let drainLastBeat = 0;
async function drainLoop() {
  if (DRAIN_ENABLED) {
    // 每 5 分钟留一行心跳，否则"排空一声不响"时无法区分是让路还是卡住了
    if (Date.now() - drainLastBeat > 5 * 60 * 1000) {
      drainLastBeat = Date.now();
      console.log(new Date().toISOString(), 'drain tick | refreshing', refreshing, '| working', working,
        '| queue', detailQueue.length, '| resigns', pendingResigns, '| cursor', drainCursor, '| until', drainUntil > Date.now() ? 'backoff' : '-');
    }
    try { await drainOnce(); } catch (e) { console.log('drain error', String((e && e.stack) || e).slice(0, 300)); }
  }
  setTimeout(drainLoop, DRAIN_GAP_MS);
}

if (DRAIN_ENABLED) {
  setTimeout(drainLoop, 90 * 1000);
  console.log('detail drain on (batch ' + DRAIN_BATCH + ' / gap ' + DRAIN_GAP_MS + 'ms)');
}

// ---- 视频入库（下载到本地）----
// 源站是 AES-128 的 HLS；ffmpeg 直接拉 m3u8 再 -c copy 存 mp4，不转码、不吃 CPU。
// 串行队列：一条 330MB 左右，同时下多个只会互相抢带宽。
const HERE = path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1'));
const FFMPEG = process.env.FFMPEG || path.resolve(HERE, '../../../data/media/runtime/ffmpeg.exe');
const FFPROBE = process.env.FFPROBE || path.resolve(HERE, '../../../data/media/runtime/ffprobe.exe');
const WEBROOT = process.env.QTOOLS_WEBROOT || path.resolve(HERE, '../../../data/media/web');
let dlQueue = [];
let dlWorking = false;

const sqlOne = (query) => sqlAsync(query, { maxBuffer: 1 << 24 }).then((s) => String(s || '').trim()).catch(() => '');

/** 探测单段流的宽高比，形如 '720/1280'；失败返回空串 */
function probeRatio(url) {
  return new Promise((resolve) => {
    execFile(FFPROBE, ['-v', 'error', '-select_streams', 'v:0', '-show_entries', 'stream=width,height',
      '-of', 'csv=p=0', url], { encoding: 'utf8', timeout: 25000, maxBuffer: 1 << 20, windowsHide: true }, (err, stdout) => {
      if (err) return resolve('');
      const m = /^(\d+),(\d+)/.exec(String(stdout || '').trim());
      if (!m) return resolve('');
      const w = Number(m[1]); const h = Number(m[2]);
      return resolve(w > 0 && h > 0 ? w + '/' + h : '');
    });
  });
}

/**
 * 按段探测宽高比并写回 video_ratios（下标=段号，测不出存空串）。
 * 目的是让前端首帧就按正确比例撑播放器：重签/缓冲期间不再先按 16:9 再跳。
 * 一个都测不出来时不覆盖已有值，避免把好数据擦掉。
 */
async function probeAndSaveRatios(id, urls) {
  const pid = Number(id);
  if (!Number.isFinite(pid) || pid <= 0 || !Array.isArray(urls) || !urls.length) return;
  try {
    const ratios = [];
    for (const u of urls.slice(0, 20)) ratios.push(await probeRatio(u));
    if (!ratios.some((r) => r)) return;
    await sqlOne("update tool_web_post set video_ratios='" + JSON.stringify(ratios).replace(/'/g, "''") + "' where id=" + pid + ';');
    // 顺手把方向也定下来（列表页「横屏/竖屏」筛选用）；已有值不覆盖，避免抖
    const first = ratios.find((r) => /^\d+\/\d+$/.test(r));
    if (first) {
      const [w, h] = first.split('/').map(Number);
      await sqlOne("update tool_web_post set orientation='" + (w >= h ? 'l' : 'p') + "' where id=" + pid + ' and orientation is null;');
    }
    console.log(new Date().toISOString(), 'ratios', pid, ratios.join(' '));
  } catch (e) {
    console.log(new Date().toISOString(), 'ratios fail', pid, String((e && e.message) || e).slice(0, 90));
  }
}
function enqueueDownload(id, index) {
  const n = Number(id);
  const i = Number(index || 0);
  if (!Number.isFinite(n) || n <= 0) return false;
  const key = n + ':' + (Number.isFinite(i) && i > 0 ? i : 0);
  if (dlQueue.includes(key)) return false;
  dlQueue.push(key);
  setImmediate(pumpDownload);
  return true;
}

function recordDownload(rec) {
  telemetry.download.last = rec;
  pushRecent(telemetry.download.recent, rec);
  telemetry.download.current = null;
}

async function pumpDownload() {
  if (dlWorking) return;
  dlWorking = true;
  try {
    while (dlQueue.length) {
      const key = dlQueue.shift();
      const [idStr, idxStr] = String(key).split(':');
      telemetry.download.current = {
        key, id: Number(idStr), index: Number(idxStr) || 0,
        startedAt: Date.now(), elapsedMs: 0, phase: '排队出队', percent: 0, durationSec: 0,
      };
      await downloadOne(Number(idStr), Number(idxStr) || 0);
    }
  } finally {
    dlWorking = false;
    telemetry.download.current = null;
  }
}

async function downloadOne(id, index) {
  const cur = telemetry.download.current;
  const mark = (phase, extra) => { if (cur) Object.assign(cur, { phase }, extra || {}); };
  const t0 = Date.now();
  // 多段视频：index 0 存 video.mp4，其余存 v2.mp4 / v3.mp4 …（批量打包时按段命名）
  const row = await sqlOne('select source_id, ifnull(video_url,\'\'), ifnull(video_urls,\'\') from tool_web_post where id=' + id + ';');
  if (!row) {
    recordDownload({ at: Date.now(), id, index, ok: false, secs: 0, sizeMb: 0, message: '帖不存在' });
    return;
  }
  const [sid, mainUrl, urlsJson] = row.split('\t');
  // index>0 时绝不退回主地址：主地址是第 1 段，退回去就会把第 1 段存成第 N 段
  // （f15913319102 与 base/-11 三份字节相同就是这么来的）
  let videoUrl = index > 0 ? '' : mainUrl;
  if (index > 0 && urlsJson) {
    try { videoUrl = (JSON.parse(urlsJson)[index] || '').replace(/\\\//g, '/'); } catch (e) { /* 保持空 */ }
  }
  // 库里存的段数可能比源站少（旧解析上限 10 段）：index 越界时先别判死刑，
  // 下面重签拿到完整列表后再决定有没有这一段
  if (!sid) {
    const why = '没有可下载地址';
    await sqlOne("update tool_web_post set download_state='error', download_error='" + why + "' where id=" + id + ';');
    recordDownload({ at: Date.now(), id, index, ok: false, secs: 0, sizeMb: 0, message: why });
    return;
  }
  const dir = WEBROOT + '/' + sid;
  const out = index > 0 ? dir + '/v' + (index + 1) + '.mp4' : dir + '/video.mp4';
  // 先写 .part 再改名：导入流程（WebAutoImportService.waitSegments）与前端都按"文件存在=下载好了"判断，
  // 直接写 out 会让它们读到半截文件（实测抓到 34.8MB 的半截 mp4，moov atom 都没有）。
  const part = out + '.part';
  try {
    fs.mkdirSync(dir, { recursive: true });
  } catch (e) { /* 已存在 */ }

  await sqlOne("update tool_web_post set download_state='running', download_percent=0, download_error=null where id=" + id + ';');
  mark('重签地址');
  try {
    // 地址经常已过期（源站 auth_key 有时效）：下载前先重签一次拿最新地址，
    // 否则 ffmpeg 直接 403，用户只看到"下载失败"却不知道是签名问题。
    try {
      const storedPageUrl = await sqlOne('select url from tool_web_post where id=' + id + ';');
      const pageUrl = await livePageUrl(storedPageUrl);
      if (pageUrl) {
        let fresh = null;
        try {
          fresh = await resign(pageUrl);
        } catch (e) {
          // 主域名也打不开时退回原地址：总比直接放弃多一次机会
          if (storedPageUrl && pageUrl !== storedPageUrl) fresh = await resign(storedPageUrl);
          else throw e;
        }
        const list = Array.isArray(fresh) ? fresh : (fresh ? [fresh] : []);
        if (list.length && list.every((u) => typeof u === 'string' && u.indexOf('http') === 0)) {
          // 同样不许退回第 1 段：重签只解析到部分段时，第 N 段就是没有地址
          const picked = index > 0 ? list[index] : list[0];
          if (picked) videoUrl = picked;
          // 段数以库里为准：重签有时只解析到部分播放器，
          // 直接用短数组覆盖会把 12 段写成 10 段（实测过）。
          const prevCount = Number((await sqlOne('select ifnull(json_length(video_urls),0) from tool_web_post where id=' + id + ';')).trim()) || 0;
          // video_url 是「第 1 段」的专用列（selectVideoUrl 的 index=0 读它），
          // 不能写成正在下载的那一段：否则第 1 段播成第 N 段（实测 148950 第 1 段成了第 12 段）
          const mainHref = String(list[0]).replace(/'/g, "''");
          if (list.length >= prevCount) {
            await sqlOne("update tool_web_post set video_url='" + mainHref + "', video_urls='" + JSON.stringify(list).replace(/'/g, "''") + "', video_count=" + list.length + ", has_video=1 where id=" + id + ';');
          } else if (index === 0) {
            await sqlOne("update tool_web_post set video_url='" + mainHref + "' where id=" + id + ';');
          }
        }
      }
    } catch (e) { /* 重签失败就按原地址试 */ }
    // 第 N 段在源站已经没有了：宁可报错，也不能拿第 1 段冒充（会存出一份重复文件）
    if (!videoUrl) {
      throw new Error('第' + (index + 1) + '段没有可用地址（源站已删或重签只解析到部分段）');
    }
    // 时长用于算进度（ffprobe 很快，失败就按未知处理）
    mark('探测时长');
    let duration = 0;
    try {
      duration = await new Promise((resolve) => {
        execFile(FFPROBE, ['-v', 'error', '-show_entries', 'format=duration', '-of', 'default=nw=1:nk=1', videoUrl],
          { encoding: 'utf8', timeout: 30000, windowsHide: true }, (err, stdout) => resolve(err ? 0 : Number(String(stdout || '').trim()) || 0));
      });
    } catch (e) { duration = 0; }

    mark('下载中', { durationSec: duration });
    await new Promise((resolve, reject) => {
      const args = [
        '-hide_banner', '-loglevel', 'error',
        '-headers', 'Referer: https://www.mrds66.com/\r\nUser-Agent: Mozilla/5.0\r\n',
        '-i', videoUrl, '-c', 'copy', '-bsf:a', 'aac_adtstoasc',
        // .part 没有扩展名，必须显式 -f mp4，否则 ffmpeg 猜不出封装格式
        '-progress', 'pipe:1', '-nostats', '-y', '-f', 'mp4', part
      ];
      const child = execFile(FFMPEG, args, { maxBuffer: 1 << 22, timeout: 60 * 60 * 1000, windowsHide: true }, (err) => (err ? reject(err) : resolve()));
      let lastPct = 0;
      if (child.stdout) {
        child.stdout.on('data', (buf) => {
          const m = String(buf).match(/out_time_ms=(\d+)/);
          if (!m || !duration) return;
          const pct = Math.min(99, Math.round((Number(m[1]) / 1e6 / duration) * 100));
          if (cur) cur.percent = pct;
          if (pct >= lastPct + 5) {
            lastPct = pct;
            sqlOne('update tool_web_post set download_percent=' + pct + ' where id=' + id + ';');
          }
        });
      }
    });

    const size = fs.existsSync(part) ? fs.statSync(part).size : 0;
    if (size < 1024 * 1024) throw new Error('文件过小，可能下载失败');
    fs.renameSync(part, out);
    // 落地名就写落地名：第 2..N 段存的是 v2.mp4/v3.mp4，写死 video.mp4 会让前端与导入流程
    // 拿到第 1 段、甚至一个不存在的路径（P0-02）
    const name = path.basename(out);
    // download_state='done' 是「整帖下好了」的承诺（后端据此不再重试）：
    // 只有第 1 段（index 0）或整帖段齐时才写，否则维持 running
    let allThere = index === 0;
    if (!allThere) {
      try {
        const cnt = Number(String(await sqlOne('select ifnull(video_count,0) from tool_web_post where id=' + id + ';')).trim()) || 0;
        allThere = cnt > 0;
        for (let k = 0; allThere && k < cnt; k += 1) {
          const f = path.join(dir, k === 0 ? 'video.mp4' : 'v' + (k + 1) + '.mp4');
          if (!fs.existsSync(f) || fs.statSync(f).size < 1024 * 1024) allThere = false;
        }
      } catch (e) { allThere = false; }
    }
    await sqlOne("update tool_web_post set download_state='" + (allThere ? 'done' : 'running') + "', download_percent=" + (allThere ? 100 : 99) + ", video_file='/web/" + sid + "/" + name + "', downloaded_at=now() where id=" + id + ';');
    console.log(new Date().toISOString(), 'download', id, 'ok', (size / 1048576).toFixed(1) + 'MB', ((Date.now() - t0) / 1000).toFixed(0) + 's');
    if (cur) cur.percent = 100;
    recordDownload({ at: Date.now(), id, index, ok: true, secs: Math.round((Date.now() - t0) / 1000), sizeMb: Number((size / 1048576).toFixed(1)), message: name });
  } catch (e) {
    try { if (fs.existsSync(part)) fs.unlinkSync(part); } catch (e2) { /* 留着也无害 */ }
    const msg = String((e && e.message) || e).slice(0, 200).replace(/'/g, ' ');
    await sqlOne("update tool_web_post set download_state='error', download_error='" + msg + "' where id=" + id + ';');
    console.log(new Date().toISOString(), 'download', id, 'fail', msg.slice(0, 120));
    recordDownload({ at: Date.now(), id, index, ok: false, secs: Math.round((Date.now() - t0) / 1000), sizeMb: 0, message: msg });
  }
}

/**
 * 存量补比例：库里已有播放地址但还没 video_ratios 的帖子，直接对存的 m3u8 跑 ffprobe。
 * 地址多半已过期（403）→ 测不出就跳过，等它下次重签时自然补上。
 */
let ratioTried = new Set();
async function ratioTick() {
  if (pendingResigns > 0) return;                       // 用户在等播放时让路
  const rows = await queryIds(
    "select id from tool_web_post where video_ratios is null and video_urls is not null and json_length(video_urls) > 0 "
    + 'order by cast(source_id as unsigned) desc limit ' + (3 + ratioTried.size));
  const pick = rows.filter((id) => !ratioTried.has(id)).slice(0, 3);
  if (!pick.length) return;
  for (const id of pick) ratioTried.add(id);
  if (ratioTried.size > 5000) ratioTried = new Set();
  telemetry.ratios.running = true;
  telemetry.ratios.lastAt = Date.now();
  telemetry.ratios.lastId = pick[pick.length - 1];
  for (const id of pick) {
    const raw = await sqlOne('select ifnull(video_urls,\'\') from tool_web_post where id=' + id + ';');
    let urls = [];
    try { urls = JSON.parse(raw) || []; } catch (e) { urls = []; }
    if (!Array.isArray(urls) || !urls.length) continue;
    await probeAndSaveRatios(id, urls);
  }
  telemetry.ratios.running = false;
}

let dbStatsCache = { at: 0, data: null };
async function dbStats() {
  if (dbStatsCache.data && Date.now() - dbStatsCache.at < 10000) return dbStatsCache.data;
  try {
    const out = String((await sqlAsync(
      "select count(*), sum(content_text is not null and content_text <> ''), sum(content_text is null), "
      + "sum(video_count > 0), sum(download_state='done'), sum(download_state='running'), sum(download_state='error'), "
      + "max(created_at), max(updated_at) from tool_web_post;", { maxBuffer: 1 << 20 })) || '').trim();
    const c = out.split('\t');
    const n = (i) => Number(c[i]) || 0;
    const data = {
      totalPosts: n(0), hasDetail: n(1), pendingDetail: n(2), videoPosts: n(3),
      downloadDone: n(4), downloadRunning: n(5), downloadError: n(6),
      latestCreatedAt: (c[7] || '').trim() || null,
      latestUpdatedAt: (c[8] || '').trim() || null,
      deadLinks: readDead().size,
      at: Date.now(),
    };
    dbStatsCache = { at: Date.now(), data };
    return data;
  } catch (e) {
    return dbStatsCache.data;
  }
}

const DETAIL_RANK = detailRank;

// ---- 一次性图文顺序回填（2026-12-27）----
// 旧抓取把「全部文字 + 全部图片」分成两段、合集帖丢掉链接；重抓才能按源站 DOM 顺序重建 blocks。
// 清单和进度落在 data/refetch-order.json（scripts/refetch-order.mjs init 生成），sidecar 重启后接着跑。
// 回填只填空：排空有待抓的空洞 / refresh / 重签 / 点开 / 翻页 都优先，队列空了才轮到它。
const REFETCH_ORDER_FILE = process.env.REFETCH_ORDER_FILE || path.resolve(HERE, '../../../data/refetch-order.json');
const REFETCH_ORDER_WINDOW = Math.max(1, Number(process.env.REFETCH_ORDER_WINDOW || 4));
const REFETCH_ORDER_TRIES = Math.max(1, Number(process.env.REFETCH_ORDER_TRIES || 2));
const REFETCH_ORDER_POLL_MS = Math.max(3000, Number(process.env.REFETCH_ORDER_POLL_MS || 10000));
const REFETCH_ORDER_ON = process.env.REFETCH_ORDER !== '0';
let orderState = null;
let orderSavedAt = 0;

function loadOrderState() {
  if (orderState) return orderState;
  try {
    const raw = JSON.parse(fs.readFileSync(REFETCH_ORDER_FILE, 'utf8'));
    if (raw && Array.isArray(raw.ids)) {
      orderState = {
        ids: raw.ids.map(Number).filter((n) => n > 0),
        total: Number(raw.total) || 0,
        done: Number(raw.done) || 0,
        failed: Array.isArray(raw.failed) ? raw.failed : [],
        tries: raw.tries && typeof raw.tries === 'object' ? raw.tries : {},
        createdAt: Number(raw.createdAt) || Date.now(),
        updatedAt: Number(raw.updatedAt) || 0,
        finishedAt: Number(raw.finishedAt) || 0,
      };
    }
  } catch (e) { orderState = null; }
  return orderState;
}

function saveOrderState(force) {
  const st = orderState;
  if (!st) return;
  const now = Date.now();
  if (!force && now - orderSavedAt < 3000) return;
  orderSavedAt = now;
  st.updatedAt = now;
  try {
    fs.mkdirSync(path.dirname(REFETCH_ORDER_FILE), { recursive: true });
    const tmp = REFETCH_ORDER_FILE + '.tmp';
    fs.writeFileSync(tmp, JSON.stringify(st));
    fs.renameSync(tmp, REFETCH_ORDER_FILE);
  } catch (e) {
    console.log(new Date().toISOString(), 'order state save failed', errText(e));
  }
}

function onOrderJobDone(id, ok) {
  const st = loadOrderState();
  if (!st) return;
  const n = Number(id);
  if (!st.ids.includes(n)) return;
  if (ok) {
    st.ids = st.ids.filter((x) => x !== n);
    st.done += 1;
    delete st.tries[n];
  } else {
    const tries = (Number(st.tries[n]) || 0) + 1;
    st.tries[n] = tries;
    if (tries >= REFETCH_ORDER_TRIES) {
      st.ids = st.ids.filter((x) => x !== n);
      st.failed.push({ id: n, tries, at: Date.now() });
      delete st.tries[n];
    }
  }
  if (!st.ids.length && !st.finishedAt) {
    st.finishedAt = Date.now();
    console.log(new Date().toISOString(), 'order backfill finished | done', st.done, '| failed', st.failed.length);
  }
  saveOrderState(true);
}

// 排空（补正文/标签/发布时间）优先于图文顺序回填：库里只要还有排空能挑到的行，回填就不往队列里喂，
// 否则 detailQueue 一直被回填占着，drainOnce 的 "detailQueue.length 就让路" 会让排空一直空转。
let drainWorkCache = { at: 0, has: true };
async function drainHasWork() {
  if (!DRAIN_ENABLED) return false;
  if (Date.now() - drainWorkCache.at < 60000) return drainWorkCache.has;
  const dead = readDead();
  const skip = dead.size ? ' and id not in (' + [...dead].join(',') + ')' : '';
  let has = true;
  try {
    const out = await sqlAsync('select id from tool_web_post where (published_full is null or content_text is null or tags is null)' + skip + ' order by id limit 1', { maxBuffer: 1 << 20 });
    has = String(out || '').trim().length > 0;
  } catch (e) { has = true; }
  drainWorkCache = { at: Date.now(), has };
  return has;
}

async function feedOrderBackfill() {
  const st = loadOrderState();
  if (!st || !st.ids.length || !REFETCH_ORDER_ON) return;
  if (refreshing || telemetry.drain.running || pendingResigns > 0) return;
  if (await drainHasWork()) return;
  const queued = new Set(detailQueue.filter((q) => q.priority === 'backfill').map((q) => q.id));
  const curId = telemetry.detail.current && telemetry.detail.current.priority === 'backfill' ? telemetry.detail.current.id : 0;
  const room = REFETCH_ORDER_WINDOW - queued.size - (curId ? 1 : 0);
  if (room <= 0) return;
  const pick = [];
  for (const id of st.ids) {
    if (pick.length >= room) break;
    if (id === curId || queued.has(id)) continue;
    pick.push(id);
  }
  if (!pick.length) return;
  enqueueDetail(pick, 'backfill');
  console.log(new Date().toISOString(), 'order backfill enqueue', pick.length, '| first', pick[0], '| last', pick[pick.length - 1], '| done', st.done + '/' + st.total, '| remaining', st.ids.length);
}

function orderBackfillLoop() {
  feedOrderBackfill().catch((e) => console.log('order backfill error', errText(e)));
  setTimeout(orderBackfillLoop, REFETCH_ORDER_POLL_MS).unref?.();
}
if (REFETCH_ORDER_ON && loadOrderState() && orderState.ids.length) {
  setTimeout(orderBackfillLoop, 15000);
  console.log('order backfill on | remaining', orderState.ids.length, '| total', orderState.total, '| window', REFETCH_ORDER_WINDOW);
}

function orderSummary() {
  const st = loadOrderState();
  if (!st) return null;
  return { enabled: REFETCH_ORDER_ON, total: st.total, done: st.done, remaining: st.ids.length, failed: st.failed.length, updatedAt: st.updatedAt || 0, finishedAt: st.finishedAt || 0 };
}

/** 队列里帖子的标题与封面（title 以 base64 传输，避免内容里的换行/制表符打乱 TSV 分列）。失败不影响队列状态。 */
async function postMetaByIds(ids) {
  const uniq = [...new Set(ids.map((n) => Number(n)).filter((n) => Number.isFinite(n) && n > 0))];
  const map = new Map();
  if (!uniq.length) return map;
  try {
    const out = String(await sqlAsync(
      "select id, replace(to_base64(ifnull(title,'')), '\\n', ''), ifnull(cover,'') from tool_web_post where id in (" + uniq.join(',') + ');',
      { maxBuffer: 1 << 22 }
    ) || '');
    for (const line of out.split('\n')) {
      const c = line.replace(/\r$/, '').split('\t');
      if (c.length < 3) continue;
      let title = '';
      try { title = Buffer.from(String(c[1]).replace(/[^A-Za-z0-9+/=]/g, ''), 'base64').toString('utf8'); } catch (e) { title = ''; }
      map.set(Number(c[0]), { id: Number(c[0]), title: title.slice(0, 200), cover: c[2] || '' });
    }
  } catch (e) { /* 元数据失败不影响队列状态 */ }
  return map;
}

async function postMetaBySourceIds(sids) {
  const uniq = [...new Set(sids.map((s) => String(s || '').trim()).filter((s) => /^\d+$/.test(s)))];
  const map = new Map();
  if (!uniq.length) return map;
  try {
    const out = String(await sqlAsync(
      "select source_id, id, replace(to_base64(ifnull(title,'')), '\\n', ''), ifnull(cover,'') from tool_web_post where source_id in (" + uniq.map((s) => "'" + s + "'").join(',') + ');',
      { maxBuffer: 1 << 22 }
    ) || '');
    for (const line of out.split('\n')) {
      const c = line.replace(/\r$/, '').split('\t');
      if (c.length < 4) continue;
      let title = '';
      try { title = Buffer.from(String(c[2]).replace(/[^A-Za-z0-9+/=]/g, ''), 'base64').toString('utf8'); } catch (e) { title = ''; }
      map.set(String(c[0]), { id: Number(c[1]), title: title.slice(0, 200), cover: c[3] || '' });
    }
  } catch (e) { /* 同上 */ }
  return map;
}

/** 组装 /status：旧的扁平字段全部保留（兼容旧调用），新增 queues / tasks / db 三块给管理端展示。 */
async function buildStatus() {
  const now = Date.now();
  const detailItems = detailQueue.slice()
    .sort((a, b) => (DETAIL_RANK(a.priority) - DETAIL_RANK(b.priority)) || (a.at - b.at))
    .map((q) => ({ id: q.id, priority: q.priority, enqueuedAt: q.at, waitMs: Math.max(0, now - q.at) }));
  const dlItems = dlQueue.slice(0, 200).map((k) => {
    const parts = String(k).split(':');
    return { key: k, id: Number(parts[0]), index: Number(parts[1]) || 0 };
  });
  const withElapsed = (o) => (o ? { ...o, elapsedMs: Math.max(0, now - o.startedAt) } : null);
  const db = await dbStats();
  // 给队列里的帖子补标题与封面（正文/下载/重签按帖子 id 或 source_id 批量查一次）
  const postIds = [];
  const sids = [];
  const collectId = (o) => { if (o && o.id !== null && o.id !== undefined && o.id !== '') postIds.push(o.id); };
  [...detailItems, telemetry.detail.current, telemetry.detail.last, ...telemetry.detail.recent].forEach(collectId);
  [...dlItems, telemetry.download.current, telemetry.download.last, ...telemetry.download.recent].forEach(collectId);
  [...telemetry.resign.inflight, telemetry.resign.last, ...telemetry.resign.recent].forEach((o) => { collectId(o); if (o && !o.id && o.sid) sids.push(o.sid); });
  const [metaById, metaBySid] = await Promise.all([postMetaByIds(postIds), postMetaBySourceIds(sids)]);
  const withPost = (o) => {
    if (!o) return o;
    let m = null;
    if (o.id !== null && o.id !== undefined && o.id !== '') m = metaById.get(Number(o.id)) || null;
    if (!m && o.sid) m = metaBySid.get(String(o.sid)) || null;
    return { ...o, id: o.id || (m && m.id) || o.id || null, title: m ? m.title : '', cover: m ? m.cover : '' };
  };
  return {
    ok: true,
    service: 'resign-sidecar',
    now,
    pid: process.pid,
    uptimeSec: Math.round(process.uptime()),
    startedAt: new Date(now - process.uptime() * 1000).toISOString(),
    node: process.version,
    browserConnected: !!(browser && browser.isConnected()),
    refreshing,
    resignPending: pendingResigns,
    resignCache: resignCache.size,
    detailPending: detailQueue.length,
    detailWorking: working,
    downloadPending: dlQueue.length,
    downloadWorking: dlWorking,
    refreshMinutes: REFRESH_MINUTES,
    rssPollMinutes: RSS_POLL_MINUTES,
    queues: {
      resign: {
        pending: pendingResigns,
        inflight: telemetry.resign.inflight.map((x) => withPost({ ...x, waitMs: Math.max(0, now - x.at) })),
        cacheSize: resignCache.size,
        cacheMax: RESIGN_CACHE_MAX,
        last: withPost(telemetry.resign.last),
        recent: telemetry.resign.recent.map(withPost),
      },
      detail: {
        pending: detailQueue.length,
        working,
        current: withPost(withElapsed(telemetry.detail.current)),
        oldestWaitMs: detailItems.length ? detailItems[0].waitMs : 0,
        counts: {
          open: detailQueue.filter((q) => q.priority === 'open').length,
          view: detailQueue.filter((q) => q.priority === 'view').length,
          backfill: detailQueue.filter((q) => q.priority === 'backfill').length,
          bg: detailQueue.filter((q) => q.priority === 'bg').length,
        },
        backfill: orderSummary(),
        maxQueue: DETAIL_QUEUE_MAX,
        items: detailItems.map(withPost),
        done: telemetry.detail.done,
        failed: telemetry.detail.failed,
        last: withPost(telemetry.detail.last),
        recent: telemetry.detail.recent.map(withPost),
        drain: {
          enabled: DRAIN_ENABLED,
          batch: DRAIN_BATCH,
          cursor: drainCursor,
          backoff: drainUntil > now,
          backoffUntil: drainUntil,
          strikes: drainStrikes,
          running: telemetry.drain.running,
          current: withElapsed(telemetry.drain.current),
          last: telemetry.drain.last,
          recent: telemetry.drain.recent,
          batches: telemetry.drain.batches,
          okTotal: telemetry.drain.okTotal,
        },
      },
      download: {
        pending: dlQueue.length,
        working: dlWorking,
        current: withPost(withElapsed(telemetry.download.current)),
        items: dlItems.map(withPost),
        last: withPost(telemetry.download.last),
        recent: telemetry.download.recent.map(withPost),
      },
    },
    tasks: {
      refresh: { ...telemetry.refresh, everyMinutes: REFRESH_MINUTES, running: refreshing },
      rss: { ...telemetry.rss, everyMinutes: RSS_POLL_MINUTES },
      ratios: { ...telemetry.ratios },
      chromeSweep: { ...telemetry.chromeSweep },
    },
    db,
  };
}

const server = http.createServer((req, res) => {
  const send = (code, obj) => { res.writeHead(code, { 'content-type': 'application/json' }); res.end(JSON.stringify(obj)); };
  const pathname = String(req.url || '').split('?')[0];
  // 管理端「运行状态」页探活与概览用；/ping 只回答活着，/status 带队列/浏览器等运行时状态
  if (req.method === 'GET' && pathname === '/ping') {
    return send(200, { ok: true, service: 'resign-sidecar', pid: process.pid, uptimeSec: Math.round(process.uptime()) });
  }
  if (req.method === 'GET' && pathname === '/status') {
    buildStatus().then((st) => send(200, st)).catch((e) => send(500, { ok: false, error: errText(e) }));
    return undefined;
  }
  if (req.method === 'POST' && req.url.startsWith('/download')) {
    let body = '';
    req.on('data', (c) => { body += c; });
    req.on('end', () => {
      let payload = {};
      try { payload = JSON.parse(body || '{}'); } catch (e) { payload = {}; }
      const queued = enqueueDownload(payload.id, Number(payload.index || 0));
      return send(200, { queued, pending: dlQueue.length, working: dlWorking });
    });
    return undefined;
  }
  if (req.method === 'GET' && req.url.startsWith('/download/status')) {
    return send(200, { pending: dlQueue.length, working: dlWorking });
  }
  if (req.method === 'POST' && req.url.startsWith('/prefetch')) {
    console.log(new Date().toISOString(), 'prefetch hit', req.url);
    let body = '';
    req.on('data', (c) => { body += c; });
    req.on('end', () => {
      let payload = {};
      try { payload = JSON.parse(body || '{}'); } catch (e) { return send(400, { error: 'bad json' }); }
      const ids = Array.isArray(payload.ids) ? payload.ids : [];
      let added = 0;
      try {
        const wantPrio = String(payload.priority || '');
        const prio = wantPrio === 'open' || wantPrio === 'bg' || wantPrio === 'backfill' ? wantPrio : 'view';
        added = enqueueDetail(ids, prio);
      } catch (e) {
        console.log(new Date().toISOString(), 'enqueue error', String((e && e.stack) || e).slice(0, 400));
      }
      return send(200, { queued: added, pending: detailQueue.length, working });
    });
    return undefined;
  }
  if (req.method === 'GET' && req.url.startsWith('/prefetch/status')) {
    return send(200, { pending: detailQueue.length, working, open: detailQueue.filter((q) => q.priority === 'open').length });
  }
  if (req.method === 'POST' && req.url.startsWith('/refresh')) {
    // 手动触发一轮拉取（后台跑，立刻返回）
    // quick=1 只抓最新一层（约 20 秒），页面刷新时用；否则跑完整轮次（约 4 分钟）
    const quick = /[?&]quick=1/.test(req.url);
    setTimeout(() => runRefresh(quick), 0);
    return send(202, { started: true, quick });
  }
  if (req.method !== 'POST' || !req.url.startsWith('/resign')) return send(404, { error: 'not found' });
  let body = '';
  req.on('data', (c) => { body += c; });
  req.on('end', () => {
    let payload = {};
    try { payload = JSON.parse(body || '{}'); } catch (e) { return send(400, { error: 'bad json' }); }
    if (!payload.url) return send(400, { error: 'missing url' });
    // 纯 HTTP 快路径可并发，不再全局串行排队；缓存与 single-flight 仍在 resign() 内，
    // 只有需要浏览器回退的任务会在 browserQueue 里串行。
    pendingResigns += 1;
    const entry = { at: Date.now(), urlTail: String(payload.url).slice(-24), id: payload.id || null, sid: sidFromUrl(payload.url) };
    telemetry.resign.inflight.push(entry);
    const t0 = Date.now();
    const finishResign = (rec) => { const r = { ...rec, sid: entry.sid || '' }; telemetry.resign.last = r; pushRecent(telemetry.resign.recent, r); };
    (async () => {
      let cacheBefore = false;
      try {
        cacheBefore = !!cacheHit(payload.url);
        // 先按库里当前主域名打开（老行的 url 可能还是已经死掉的旧主机）
        const target = await livePageUrl(payload.url);
        let fresh = await resign(target);
        if ((!fresh || !fresh.length) && target !== payload.url) {
          console.log(new Date().toISOString(), 'resign 主域名打不开，退回原地址重试', payload.url.slice(-24));
          fresh = await resign(payload.url);
        }
        const list = Array.isArray(fresh) ? fresh : (fresh ? [fresh] : []);
        const cached = cacheBefore;
        console.log(new Date().toISOString(), 'resign', payload.url.slice(-24), '->', list.length ? list.length + ' 条' : 'empty', (Date.now() - t0) + 'ms', cached ? '(cache)' : '');
        if (!list.length) {
          finishResign({ at: Date.now(), urlTail: entry.urlTail, id: entry.id, ok: false, count: 0, ms: Date.now() - t0, cached, error: 'no m3u8 found' });
          return send(502, { error: 'no m3u8 found' });
        }
        // 同时给 url（兼容旧调用）和 urls（多视频按 index 取）
        send(200, { url: list[0], urls: list });
        finishResign({ at: Date.now(), urlTail: entry.urlTail, id: entry.id, ok: true, count: list.length, ms: Date.now() - t0, cached, error: null });
        // 顺序探测宽高比并入库（后台跑，不占重签响应时间）
        if (payload.id) setImmediate(() => { probeAndSaveRatios(payload.id, list); });
      } catch (e) {
        console.log(new Date().toISOString(), 'resign failed', String(e.message).slice(0, 120));
        finishResign({ at: Date.now(), urlTail: entry.urlTail, id: entry.id, ok: false, count: 0, ms: Date.now() - t0, cached: cacheBefore, error: errText(e, 200) });
        send(502, { error: String(e.message).slice(0, 200) });
      } finally {
        pendingResigns = Math.max(0, pendingResigns - 1);
        const k = telemetry.resign.inflight.indexOf(entry);
        if (k >= 0) telemetry.resign.inflight.splice(k, 1);
      }
    })();
  });
});

server.listen(PORT, '127.0.0.1', () => console.log('mrd-s resign sidecar on http://127.0.0.1:' + PORT));
process.on('SIGTERM', async () => { if (browser) await browser.close().catch(() => {}); process.exit(0); });
