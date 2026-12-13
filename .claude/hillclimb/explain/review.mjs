import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const flow = process.argv[2] ?? '.claude/hillclimb/explain';
const variant = process.argv[3] ?? 'baseline';
const vdir = join(flow, variant);
const jsonl = p => existsSync(p) ? readFileSync(p, 'utf8').split('\n').filter(l => l.trim()).map(l => JSON.parse(l)) : [];
const st = JSON.parse(readFileSync(join(flow, '_state.json'), 'utf8'));
const rows = jsonl(join(vdir, 'results.jsonl')).sort((a, b) => a.prompt_id.localeCompare(b.prompt_id) || a.rep - b.rep);
const errors = jsonl(join(vdir, 'errors.jsonl'));
const metrics = st.metrics.map(m => m.id);
const mean = v => v.reduce((a, b) => a + b, 0) / v.length;
const median = v => { const s = [...v].sort((a, b) => a - b); return s.length ? s[Math.floor((s.length - 1) / 2)] : null; };
const pct = x => x == null ? '-' : `${Math.round(x * 100)}%`;
const byCase = new Map();
for (const r of rows) byCase.set(r.prompt_id, [...(byCase.get(r.prompt_id) ?? []), r]);

const lines = [`# ${variant}: ${byCase.size} cases, ${rows.length} rows, ${errors.length} failed attempts`, ''];
for (const m of metrics) {
  const per = [...byCase.values()].map(reps => reps.map(r => r.grade?.[m]).filter(x => typeof x === 'number')).filter(v => v.length).map(mean);
  if (!per.length) { lines.push(`- ${m}: no scores`); continue; }
  const mu = mean(per), sd = Math.sqrt(per.reduce((a, x) => a + (x - mu) ** 2, 0) / Math.max(1, per.length - 1));
  lines.push(`- ${m}: ${pct(mu)} ± ${pct(1.96 * sd / Math.sqrt(per.length))} (95% CI, ${per.length} cases)`);
}
const price = (model, u) => { const p = st.prices?.[model]; return p && u ? (u.input_tokens * p.in + u.output_tokens * p.out) / 1e6 : null; };
const app = rows.map(r => price(r.model, r.usage)).filter(x => x != null);
const jud = rows.map(r => price(r.judge_model, r.judge_usage)).filter(x => x != null);
const errCost = errors.flatMap(e => [price(e.model, e.usage), price(e.judge_model, e.judge_usage)]).filter(x => x != null);
const tally = k => Object.entries(rows.reduce((a, r) => ({ ...a, [r[k] ?? 'none']: (a[r[k] ?? 'none'] ?? 0) + 1 }), {})).map(([k, n]) => `${k} ${n}`).join(', ');
const med = k => median(rows.map(r => r[k]).filter(x => typeof x === 'number'));
lines.push('', `- stop_reason: ${tally('stop_reason')}`, `- model: ${tally('model')}`,
  `- median words ${med('words')}, out tokens ${med('out_tokens')}, latency ${med('latency_s')?.toFixed(1)} s, first text ${med('ttft_s')?.toFixed(1)} s`,
  `- cost: app $${app.reduce((a, b) => a + b, 0).toFixed(3)} over ${app.length} rows, judge $${jud.reduce((a, b) => a + b, 0).toFixed(3)}, failed attempts $${errCost.reduce((a, b) => a + b, 0).toFixed(3)}`,
  `- retries: app ${rows.reduce((a, r) => a + (r.meta?.retries ?? 0), 0)}, judge ${rows.reduce((a, r) => a + (r.meta?.judge_retries ?? 0), 0)}`,
  `- failed attempts: ${errors.map(e => `${e.prompt_id} rep${e.rep} ${e.failure_class}: ${String(e.error).slice(0, 160)}`).join('; ') || 'none'}`);
const base = process.argv[4];
if (base) {
  const caseMeans = (rs, get) => {
    const m = new Map();
    for (const r of rs) { const x = get(r); if (typeof x === 'number') m.set(r.prompt_id, [...(m.get(r.prompt_id) ?? []), x]); }
    return new Map([...m].map(([k, v]) => [k, mean(v)]));
  };
  const baseRows = jsonl(join(flow, base, 'results.jsonl'));
  const harnesses = rs => [...new Set(rs.map(r => `${r.harness?.slice(0, 12) ?? 'unrecorded'} judged by ${r.judge_model ?? 'unrecorded'}`))].sort().join(', ');
  if (harnesses(rows) !== harnesses(baseRows))
    lines.push('', `warning: ${variant} (${harnesses(rows)}) and ${base} (${harnesses(baseRows)}) were scored under different harnesses or judges`);
  const fields = [...metrics.map(m => [m, r => r.grade?.[m], 100]), ...['words', 'out_tokens', 'latency_s', 'ttft_s'].map(k => [k, r => r[k], 1])];
  lines.push('', `${variant} - ${base}, paired per case (95% CI, points for metrics):`, '');
  for (const [name, get, scale] of fields) {
    const a = caseMeans(baseRows, get), b = caseMeans(rows, get);
    const d = [...b.keys()].filter(k => a.has(k)).map(k => (b.get(k) - a.get(k)) * scale);
    if (d.length < 2) { lines.push(`- ${name}: fewer than 2 paired cases`); continue; }
    const mu = mean(d), ci = 1.96 * Math.sqrt(d.reduce((s, x) => s + (x - mu) ** 2, 0) / (d.length - 1)) / Math.sqrt(d.length);
    lines.push(`- ${name}: ${mu >= 0 ? '+' : ''}${mu.toFixed(1)} ± ${ci.toFixed(1)}${Math.abs(mu) > ci ? ' (significant)' : ''}, ${d.length} cases`);
  }
}
const summary = lines.join('\n');

const fence = t => '`'.repeat(Math.max(3, ...[...String(t).matchAll(/`+/g)].map(m => m[0].length + 1)));
for (const r of rows) {
  const trace = existsSync(join(vdir, 'traces', `${r.prompt_id}_rep${r.rep}.json`)) ? JSON.parse(readFileSync(join(vdir, 'traces', `${r.prompt_id}_rep${r.rep}.json`), 'utf8')) : [];
  const answer = trace.find(t => t.role === 'assistant')?.content ?? '';
  lines.push('', '---', '', `## ${r.prompt_id} rep${r.rep} (${(r.tags ?? []).join(', ')})`, '',
    metrics.map(m => `${m} **${r.grade?.[m] ?? '-'}**`).join(' | '), '',
    `stop_reason ${r.stop_reason}, ${r.words} words, ${r.usage?.output_tokens ?? '-'} out tokens, ${r.latency_s?.toFixed(1)} s`, '');
  for (const [k, v] of Object.entries(r.explanation ?? {})) lines.push(`- **${k}**: ${v}`);
  const f = fence(answer);
  lines.push('', `Answer, traces/${r.prompt_id}_rep${r.rep}.json:`, '', f + 'text', answer, f);
}
writeFileSync(join(vdir, 'review.md'), lines.join('\n') + '\n');
console.log(summary);
console.log(`\nwrote ${join(vdir, 'review.md')}`);
