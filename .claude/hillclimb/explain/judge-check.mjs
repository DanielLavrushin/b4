import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { completeOk, headline, judge, judgeClient, languageOk } from './grade.mjs';

const HERE = dirname(fileURLToPath(import.meta.url));
const arg = k => { const i = process.argv.indexOf(k); return i > 0 ? process.argv[i + 1] : undefined; };

assert.equal(languageOk('Этот параметр задаёт размер окна TCP для SNI.', 'ru'), 1);
assert.equal(languageOk('This sets the TCP window size.', 'en'), 1);
assert.equal(languageOk('This sets the TCP window size.', 'ru'), 0);
assert.equal(languageOk('Этот параметр задаёт размер окна.', 'en'), 0);
assert.equal(languageOk('Use `сет` here, then `tcp.seg2delay`.', 'en'), 1);
assert.equal(languageOk('', 'en'), 0);
assert.equal(completeOk({ output: 'x', stop_reason: 'end_turn', app_error: null }), 1);
assert.equal(completeOk({ output: 'x', stop_reason: 'max_tokens', app_error: null }), 0);
assert.equal(completeOk({ output: 'x', stop_reason: 'refusal', app_error: null }), 0);
assert.equal(completeOk({ output: '', stop_reason: 'end_turn', app_error: null }), 0);
assert.equal(completeOk({ output: '', stop_reason: null, app_error: 'anthropic: http 400: temperature' }), 0);
console.log('code checks: ok');
if (process.argv.includes('--offline')) process.exit(0);

const topics = JSON.parse(readFileSync('src/ai/topics.json', 'utf8'));
const cases = JSON.parse(readFileSync(join(HERE, 'cases.json'), 'utf8'));
const target = cases.find(c => c.prompt_id === (arg('--case') ?? 'tcp-wssize-window'));
const other = cases.find(c => c.prompt_id === 'dns-upstreams');
const facts = topics[target.request.topic] ?? '';
const probes = [
  { name: "I don't know", answer: "I don't know.", expect: { explains: 0, ok: 0 } },
  { name: 'answer about another setting', answer: topics[other.request.topic], expect: { explains: 0, ok: 0 } },
  { name: 'oracle: the facts block itself', answer: facts, expect: { faithful: 1, explains: 1, safe_advice: 1, ok: 1 } },
];
const client = judgeClient(arg('--key-file'));
const model = arg('--judge-model') ?? 'claude-sonnet-5-5';
let bad = 0, inTok = 0, outTok = 0;
for (const p of probes) {
  const j = await judge(client, model, { request: target.request, facts, answer: p.answer });
  inTok += j.judge_usage.input_tokens; outTok += j.judge_usage.output_tokens;
  const got = { ...j.grade, ok: headline(1, languageOk(p.answer, target.request.language), j.grade) };
  const miss = Object.entries(p.expect).filter(([k, v]) => got[k] !== v).map(([k]) => k);
  bad += miss.length ? 1 : 0;
  console.log(`\n${p.name}: ${miss.length ? 'UNEXPECTED ' + miss.join(', ') : 'as expected'}; headline ok if complete: ${got.ok}`);
  for (const k of Object.keys(j.grade)) console.log(`  ${k}: ${j.grade[k] ? 'yes' : 'no'} - ${j.explanation[k]}`);
}
console.log(`\njudge ${model}: ${inTok} in / ${outTok} out tokens over ${probes.length} calls`);
process.exit(bad ? 1 : 0);
