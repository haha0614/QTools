
import fs from 'node:fs';
import path from 'node:path';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { rows, execStdin } from '../lib/db.mjs';
const run = promisify(execFile);
const HERE = path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1'));
const FF = process.env.FFMPEG || path.resolve(HERE, '../../../data/media/runtime/ffmpeg.exe');
const FFPROBE = process.env.FFPROBE || path.resolve(HERE, '../../../data/media/runtime/ffprobe.exe');
const OUT_ROOT = process.env.QTOOLS_WEBROOT || path.resolve(HERE, '../../../data/media/web');
const LIMIT = Number(process.env.LIMIT || 3);

const recs = rows('select id, source_id, video_url from tool_web_post where length(video_url) > 10 order by id desc limit ' + LIMIT)
  .map(([id, sid, url]) => ({ id, sid, url }));

fs.mkdirSync(OUT_ROOT, { recursive: true });
// 抽帧落点（百分比）：片头/中段/片尾各几张，够列表封面 + 详情预览条
const RATIOS = [0.05, 0.2, 0.4, 0.6, 0.8, 0.95];

for (const r of recs) {
  const dir = path.join(OUT_ROOT, r.sid);
  fs.mkdirSync(dir, { recursive: true });
  // 落点按真实时长算：原来把「百分比」当固定 60 秒，长视频 6 帧全挤在片头、短片后面必然失败（P1-11）
  let dur = 0;
  try {
    const probe = await run(FFPROBE, ['-v', 'error', '-show_entries', 'format=duration', '-of', 'default=nw=1:nk=1', r.url], { timeout: 30000 });
    dur = Number(String(probe.stdout || '').trim()) || 0;
  } catch (e) { dur = 0; }
  if (!dur) { console.log('frames', r.sid, 'skip: 取不到视频时长'); continue; }
  let ok = 0;
  for (let i = 0; i < RATIOS.length; i++) {
    const out = path.join(dir, 'f' + i + '.jpg');
    if (fs.existsSync(out) && fs.statSync(out).size > 1000) { ok++; continue; }
    try {
      await run(FF, ['-hide_banner','-nostdin','-v','error','-ss', String(RATIOS[i] * dur), '-i', r.url, '-frames:v','1','-vf','scale=480:-2', '-y', out], { timeout: 60000 });
      if (fs.existsSync(out) && fs.statSync(out).size > 1000) ok++;
    } catch (e) { /* 该落点失败不影响其它 */ }
  }
  // 一帧都没抽到就别动封面：cover 可能是 crawl-feeds 抽好的，覆盖成不存在的 f2.jpg 会 404
  if (ok === 0) { console.log('frames', r.sid, 'skip: 0 帧成功，保留原封面'); continue; }
  const cover = '/web/' + r.sid + '/f2.jpg';
  const upd = "update tool_web_post set cover='" + cover + "' where id=" + r.id + ';';
  await execStdin(upd);
  console.log('frames', r.sid, ok + '/' + RATIOS.length, '->', cover);
}
