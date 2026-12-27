import { sql } from '../lib/db.mjs';
import { fetchText, parseArchives } from './lib/collect.mjs';
import { openBrowser } from './lib/browser-fetch.mjs';

/**
 * 归档页抓取
 *
 * 归档页是纯文字列表（"12-11 标题"），没有封面也不需要滚动加载。
 * 默认走纯 HTTP（快）；站点对 HTTP 返回 Cloudflare 挑战时用 CRAWLER=browser：
 * 无头 Chrome 只负责把渲染后的 HTML 取回来，解析/落库仍是同一套 parseArchives。
 */

const BASE = process.env.BASE || 'https://able.nwfuhxhj.cc';
const FROM = Number(process.env.FROM || 1);
const TO = Number(process.env.TO || 5);
const DRY = process.env.DRY === '1';
const USE_BROWSER = process.env.CRAWLER === 'browser';

const esc = (s) => String(s == null ? '' : s).replace(/\\/g, '\\\\').replace(/'/g, "''");
const t0 = Date.now();

const browser = USE_BROWSER ? await openBrowser() : null;
const getText = (url) => (browser ? browser.text(url) : fetchText(url));

let total = 0, inserted = 0;
try {
  let rank = Number(sql('select coalesce(max(source_rank),0) from tool_web_post;').trim()) || 0;

  for (let page = FROM; page <= TO; page++) {
    let cards;
    try {
      cards = parseArchives(await getText(BASE + '/archives/page/' + page + '/'));
    } catch (e) {
      console.log(' page', page, 'nav fail', String((e && e.message) || e).slice(0, 80));
      continue;
    }
    const values = [];
    for (const c of cards) {
      total += 1;
      rank += 1;
      // 归档页只给「月-日」，硬推年份会造出假数据；真日期等详情抓取覆盖
      const dateText = c.mm + ' 月 ' + c.dd + ' 日';
      values.push("('mrds','" + esc(c.id) + "','" + esc(c.title) + "','" + esc(dateText) + "','" + esc(BASE + '/archives/' + c.id + '/') + "'," + rank + ')');
      inserted += 1;
    }
    if (!DRY) {
      for (let i = 0; i < values.length; i += 200) {
        sql('insert into tool_web_post (source, source_id, title, published_at, url, source_rank) values '
          + values.slice(i, i + 200).join(',')
          // 只补"没有年份"的行：详情抓来的真日期（含「年」）绝不能被归档页的月日覆盖
          + " on duplicate key update published_at = if(published_at like '%年%', published_at, values(published_at)), date_inferred = 0;");
      }
    }
    console.log(' page', page, '| cards', cards.length, '| inserted', values.length, '| took', Date.now() - t0 + 'ms');
  }
} finally {
  if (browser) await browser.close();
}

// 一条都没解析到 = 源站改版或被挑战：让 refresh-latest 记 FAILED，而不是静默"成功抓了 0 条"
if (!total) {
  console.log('WARN 归档页 0 条：源站可能改版/被挑战，可用 CRAWLER=browser 走无头 Chrome 取页');
  process.exitCode = 2;
}
console.log(DRY ? 'DRY ' : '', 'done | cards', total, '| inserted(ignore)', inserted, '| took', Date.now() - t0 + 'ms');
console.log(sql('select count(*) from tool_web_post;'));