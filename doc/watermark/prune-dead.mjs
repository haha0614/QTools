#!/usr/bin/env node
/**
 * 清理 data/detail-dead.json 里确认已死的帖子（源站删了、永远不会有日期/正文/封面）。
 *
 * 为什么留脚本而不是手动 delete：删库前必须留可复原的证据，而且要再确认一次引用。
 *   1. 先用 mysqldump 把命中的行导出成 data/backup-dead-posts-<时间>.sql（--complete-insert，可直接回灌）
 *   2. 再查一遍引用表，有任何引用就拒绝删（宁可留着脏数据，也不留悬空外键）
 *   3. 只有 DELETE=1 才真的动手，默认 DRY（只报告）
 *
 * 前置：先跑 `PRUNE=1 node verify-dead.mjs` 复核名单 —— 名单是缓存，会过期。
 *
 * 用法：
 *   node prune-dead.mjs            # 报告：多少条、引用多少
 *   DELETE=1 node prune-dead.mjs   # 备份 → 删收藏引用 → 删帖子 → 从名单移除
 */
import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { rows, sql, dbPassword, MYSQL, DB } from '../lib/db.mjs';

const ROOT = 'D:/project/QTools-All';
const F = path.join(ROOT, 'data/detail-dead.json');
const DELETE = process.env.DELETE === '1';
const REF_TABLES = [['tool_web_download', 'post_id'], ['tool_web_subtitle', 'post_id'], ['tool_web_user_item', 'post_id']];

const known = JSON.parse(fs.readFileSync(F, 'utf8')).map(String);
const alive = new Set(rows("select id from tool_web_post where id in (" + (known.join(',') || '0') + ")").map((r) => String(r[0])));
const ids = known.filter((id) => alive.has(id));
console.log('名单 ' + known.length + ' 条，库里还有 ' + ids.length + ' 条');

const inList = '(' + ids.join(',') + ')';
const refs = {};
for (const [t, col] of REF_TABLES) refs[t] = Number(rows('select count(*) from ' + t + ' where ' + col + ' in ' + inList)[0][0]);
console.log('引用', JSON.stringify(refs));

const blockRefs = ['tool_web_download', 'tool_web_subtitle'].filter((t) => refs[t] > 0);
if (blockRefs.length) {
  console.log('拒绝删除：' + blockRefs.join('/') + ' 还有引用（删了会留下打不开的下载记录/字幕）。先决定这些引用怎么处理。');
  process.exit(1);
}

if (!DELETE) {
  console.log('DRY：要真的删，加 DELETE=1（会先备份到 data/backup-dead-posts-<时间>.sql）');
  process.exit(0);
}

const stamp = new Date().toISOString().replace(/[-:T]/g, '').slice(0, 14);
const dump = path.join(ROOT, 'data/backup-dead-posts-' + stamp + '.sql');
const mysqldump = MYSQL.replace(/mysql(\.exe)?$/i, 'mysqldump$1');
const dumpTable = (table, where) => execFileSync(mysqldump, [
  '-h' + DB.host, '-P' + DB.port, '-u' + DB.user, '--protocol=TCP',
  '--no-create-info', '--complete-insert', '--skip-extended-insert', '--default-character-set=utf8mb4',
  '--where=' + where, DB.database, table,
], { env: { ...process.env, MYSQL_PWD: dbPassword() }, maxBuffer: 256 * 1024 * 1024 }).toString();

const parts = ['use qtools;', '-- 备份时间 ' + stamp + '，来源 data/detail-dead.json（源站已删帖）', dumpTable('tool_web_post', 'id in ' + inList)];
if (refs.tool_web_user_item > 0) parts.push(dumpTable('tool_web_user_item', 'post_id in ' + inList));
fs.writeFileSync(dump, parts.join('\n'));
console.log('备份 ' + dump + '（' + fs.statSync(dump).size + ' B）');

if (refs.tool_web_user_item > 0) sql('delete from tool_web_user_item where post_id in ' + inList);
sql('delete from tool_web_post where id in ' + inList);
fs.writeFileSync(F, JSON.stringify(known.filter((id) => !ids.includes(id))));
console.log('已删 ' + ids.length + ' 条帖子' + (refs.tool_web_user_item ? ' + ' + refs.tool_web_user_item + ' 条收藏引用' : '') + '；名单剩 ' + JSON.parse(fs.readFileSync(F, 'utf8')).length + ' 条');
