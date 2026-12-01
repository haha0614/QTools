const BASE = process.env.BASE;
const r = await fetch(BASE + '/category/mrds/', { headers: { 'user-agent': 'Mozilla/5.0' } });
const html = await r.text();
console.log('status', r.status, 'len', html.length);
const re = /archives\/(\d+)/g;
const seen = [];
let m;
while ((m = re.exec(html))) if (!seen.includes(m[1])) seen.push(m[1]);
console.log('order', seen.slice(0, 12).join(','));
// 每张卡片附近的日期与标题
for (const id of seen.slice(0, 8)) {
  const i = html.indexOf('archives/' + id);
  const seg = html.slice(Math.max(0, i - 700), i + 400).replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ');
  const d = seg.match(/(\d{4})\s*年\s*(\d{1,2})\s*月\s*(\d{1,2})\s*日/);
  console.log(id, '|', d ? d[0] : 'no-date', '|', seg.slice(-90).trim());
}
