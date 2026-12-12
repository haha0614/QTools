import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { sql } from '../lib/db.mjs';
import { fetchText, parseArchives } from './lib/collect.mjs';

/**
 * 归档页抓取（纯 HTTP 版）
 *
 * 归档页是纯文字列表（"12-11 标题"），没有封面也不需要滚动加载：
 * 实测 /archives/page/1/ 296 条 1014ms、page2 290 条 504ms，与浏览器条数一致。
 * 旧实现保留在 crawl-archives.browser.mjs，站点改版/被挑战时用 CRAWLER=browser 兜底。
 */

const HERE = path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1'));
const BASE = process.env.BASE || 'https://able.nwfuhxhj.cc';
const FROM = Number(process.env.FROM || 1);
const TO = Number(process.env.TO || 5);
const DRY = process.env.DRY === '1';

if (process.env.CRAWLER === 'browser') {
  execFileSync(process.execPath, [path.join(HERE, 'crawl-archives.browser.mjs')], { stdio: 'inherit', env: process.env });
  process.exit(0);
}

const esc = (s) => String(s == null ? '' : s).replace(/\\/g, '\\\\').replace(/'/g, "''");
const t0 = Date.now();

let total = 0, inserted = 0;
let rank = Number(sql('select coalesce(max(source_rank),0) from tool_web_post;').trim()) || 0;

for (let page = FROM; page <= TO; page++) {
  let cards;
  try {
    cards = parseArchives(await fetchText(BASE + '/archives/page/' + page + '/'));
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

// 一条都没解析到 = 源站改版或被挑战：让 refresh-latest 记 FAILED，而不是静默"成功抓了 0 条"
if (!total) {
  console.log('WARN 归档页 0 条：源站可能改版/被挑战，可用 CRAWLER=browser 走旧实现兜底');
  process.exitCode = 2;
}
console.log(DRY ? 'DRY ' : '', 'done | cards', total, '| inserted(ignore)', inserted, '| took', Date.now() - t0 + 'ms');
console.log(sql('select count(*) from tool_web_post;'));
