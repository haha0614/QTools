import fs from 'node:fs'
import crypto from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { chromium } from 'playwright-core'

const YML = 'E:/111/project/QTools/QTools/qtools-admin/src/main/resources/secret.yml'
const lines = fs.readFileSync(YML, 'utf8').split(/\r?\n/)
let phase = 0, secret = ''
for (const raw of lines) {
  const line = raw.replace(/#.*$/, '')
  if (/^qtools:\s*$/.test(line)) { phase = 1; continue }
  if (phase === 1 && /^\s+app:\s*$/.test(line)) { phase = 2; continue }
  if (phase === 2 && /^\s+jwt:\s*$/.test(line)) { phase = 3; continue }
  if (phase === 3) { const m = line.match(/^\s+secret:\s*(.+?)\s*$/); if (m) { secret = m[1].replace(/^['"]|['"]$/g, ''); break } }
}
const b64 = (o) => Buffer.from(JSON.stringify(o)).toString('base64url')
const jti = crypto.randomUUID()
const now = Math.floor(Date.now() / 1000)
const head = b64({ alg: 'HS256' })
const body = b64({ sub: '20', jti, iss: 'qtools-app', scope: 'app', iat: now, exp: now + 6 * 3600 })
const token = head + '.' + body + '.' + crypto.createHmac('sha256', Buffer.from(secret, 'utf8')).update(head + '.' + body).digest('base64url')
execFileSync('E:/111/project/QTools/tools/mysql/bin/mysql.exe', ['-h127.0.0.1', '-P3307', '-uroot', '-e', "use qtools; insert into app_user_token (user_id, token_id, user_agent, ip, expires_at, revoked) values (20, '" + jti + "', 'e2e-ui-test', '127.0.0.1', date_add(now(), interval 6 hour), 0);"], { env: { ...process.env, MYSQL_PWD: 'dqq1107.' } })

const browser = await chromium.launch({ executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe', headless: true, args: ['--mute-audio', '--no-sandbox'] })
const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
await page.goto('http://localhost/tool/mrds', { waitUntil: 'domcontentloaded' })
await page.waitForTimeout(2000)
await page.click('.mr-dl-toggle')
await page.waitForTimeout(1200)
const texts = () => page.locator('.mr-dl-state').allInnerTexts()
console.log('BASE ' + JSON.stringify(await texts()))

const shot = 'E:/111/project/QTools/tmp/dl-real-seg.png'
const res = await fetch('http://localhost/api/tool/web/save-media', {
  method: 'POST', headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + token },
  body: JSON.stringify({ postId: 148950, recordId: 13, kind: 'video', params: { rating: 'restricted', persons: [{ name: '素人', role: '' }] } }),
})
const out = await res.json()
console.log('SAVE status=' + res.status + ' ok=' + out.ok + ' msg=' + (out.message || ''))

let last = ''
let shotTaken = false
const t0 = Date.now()
while (Date.now() - t0 < 32000) {
  let cur = []
  try { cur = await texts() } catch {}
  const joined = cur.join(' | ')
  if (joined !== last) {
    console.log('t+' + Math.round((Date.now() - t0) / 1000) + 's ' + JSON.stringify(cur))
    last = joined
  }
  if (!shotTaken && cur.some((s) => /补段\s*\d+\s*\//.test(s))) { await page.screenshot({ path: shot }); console.log('SHOT ' + shot); shotTaken = true }
  await page.waitForTimeout(200)
}
await browser.close()