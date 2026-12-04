#!/usr/bin/env node
/**
 * 把 QTools-C/dist 同步进 media-server/internal/web/static，供 go:embed 打进单文件 exe。
 *
 * 为什么不把 dist 提交进仓：
 *   - dist 在 QTools-C 里本来就是 gitignore 的构建产物，每次 vite build 都会换 hash 文件名；
 *     提交进来会让每次前端改动都产生 ~9 MB 的二进制 diff。
 * 所以流程固定成两步（换机也一样）：
 *   cd QTools-C && npx vite build
 *   node QTools/media-server/scripts/sync-web.mjs
 *   cd QTools/media-server && go build …
 *
 * 同步是「先清空再整拷」：vite 换了 hash 之后旧文件必须消失，否则 dist 会越滚越大。
 * .gitkeep 保留（仓库里靠它让 internal/web/static 目录存在，go:embed 才不会报 no matching files）。
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const SERVER = path.resolve(HERE, '..');          // QTools/media-server
const SRC = path.resolve(SERVER, '../../QTools-C/dist');
const DST = path.join(SERVER, 'internal/web/static');

function fail(msg) {
  console.error('✗ ' + msg);
  process.exit(1);
}

if (!fs.existsSync(path.join(SRC, 'index.html'))) {
  fail(`源目录没有 index.html：${SRC}\n  先构建前端：cd QTools-C && npx vite build`);
}

// 先清空（保留 .gitkeep），再整拷
fs.rmSync(DST, { recursive: true, force: true });
fs.mkdirSync(DST, { recursive: true });
fs.cpSync(SRC, DST, { recursive: true });

// .gitkeep 还原成空文件，保证 git 状态干净
fs.writeFileSync(path.join(DST, '.gitkeep'), '');

function walk(dir, out = []) {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) walk(p, out);
    else out.push(p);
  }
  return out;
}

const files = walk(DST);
const bytes = files.reduce((n, f) => n + fs.statSync(f).size, 0);
const rel = (p) => path.relative(SERVER, p).replace(/\\/g, '/');
console.log(`✓ ${rel(SRC)} → ${rel(DST)}`);
console.log(`  ${files.length} 个文件，${(bytes / 1048576).toFixed(2)} MB`);
console.log('  下一步：cd QTools/media-server && go build -trimpath -ldflags "-s -w" -o ../../tools/media-server.exe ./cmd/media-server');
