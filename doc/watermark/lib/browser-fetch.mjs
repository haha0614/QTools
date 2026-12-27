/**
 * 无头 Chrome 取页（CRAWLER=browser）。
 *
 * 源站对纯 HTTP 返回 Cloudflare JS 挑战（403 + PoW 脚本），Node fetch 拿不到正文，只有真浏览器执行 JS 能过。
 * 浏览器只负责取回「渲染后的 HTML / XML 原文」，解析与落库仍走各脚本原有的 parseArchives / parseCards / parseRss，
 * 避免再维护第二套 DOM 解析（旧 *.browser.mjs 的封面抽取已跟不上站点改版）。
 */
import { chromium } from 'playwright-core';
import fs from 'node:fs';

export function findChrome() {
  const list = [
    process.env.CHROME_PATH,
    'C:/Program Files/Google/Chrome/Application/chrome.exe',
    'C:/Program Files (x86)/Google/Chrome/Application/chrome.exe',
  ].filter(Boolean);
  const exe = list.find((p) => { try { return fs.existsSync(p); } catch { return false; } });
  if (!exe) throw new Error('未找到 Chrome，可用 CHROME_PATH 指定');
  return exe;
}

export async function openBrowser() {
  const browser = await chromium.launch({
    executablePath: findChrome(),
    headless: process.env.HEADLESS !== '0',
    args: ['--mute-audio', '--disable-blink-features=AutomationControlled'],
  });
  const ctx = await browser.newContext({ viewport: { width: 1300, height: 950 } });
  const page = await ctx.newPage();

  const read = () => page.evaluate(() => {
    const html = document.documentElement.outerHTML || '';
    const pre = document.querySelector('body > pre');
    const xml = pre && /^\s*<\?xml|<rss/i.test(pre.textContent || '') ? pre.textContent : '';
    const bodyText = document.body ? (document.body.innerText || '') : '';
    const challenge = /sha256\(c\+":"\+n\)/.test(html) || (document.title === 'Loading' && html.length < 5000);
    return { html, xml, bodyLen: bodyText.length, challenge };
  });

  /** 取一页：goto 后首响应可能还是 403 挑战页，轮询到真实内容出现再返回 HTML（或 RSS 的 XML 原文） */
  async function text(url, { timeoutMs = 60000 } = {}) {
    await page.goto(url, { waitUntil: 'domcontentloaded', timeout: timeoutMs });
    const deadline = Date.now() + timeoutMs;
    let snap = null;
    while (Date.now() < deadline) {
      await page.waitForTimeout(400);
      try { snap = await read(); } catch { continue; }
      if (!snap.challenge && (snap.xml || snap.bodyLen > 200)) break;
    }
    if (!snap || snap.challenge || (!snap.xml && snap.bodyLen <= 200)) {
      throw new Error('browser fetch timeout ' + url);
    }
    await page.waitForTimeout(600);
    let out = null;
    for (let i = 0; i < 3 && !out; i++) {
      try { out = await read(); } catch { await page.waitForTimeout(400); }
    }
    if (!out) throw new Error('browser read fail ' + url);
    return out.xml || out.html;
  }

  return { text, close: () => browser.close() };
}