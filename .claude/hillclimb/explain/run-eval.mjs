#!/usr/bin/env node

import { createHash } from 'node:crypto';
import { closeSync, constants as FS, existsSync, fstatSync, ftruncateSync, lstatSync, mkdirSync, openSync, readFileSync, realpathSync, writeFileSync, writeSync } from 'node:fs';
import { dirname, isAbsolute, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { completeOk, headline, judge, judgeClient, languageOk, readKey } from './grade.mjs';

const WIN = process.platform === 'win32';
const NOFOLLOW = WIN ? 0 : FS.O_NOFOLLOW;
const lstatOrNull = p => { try { return lstatSync(p); } catch (e) { if (e?.code === 'ENOENT') return null; throw e; } };
const isSymlink = p => lstatOrNull(p)?.isSymbolicLink() === true;
const ESC_SEQ = /\x1b\[[0-?]*[ -\/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?|\x1b[@-_]/g;
const CONTROL = /[\x00-\x1f\x7f-\x9f]/g;
const termSafe = s => String(s).replace(ESC_SEQ, '').replace(CONTROL, '');
const eprint = (...a) => console.error(...a.map(termSafe));
let flowRealRoot = null;
function assertInFlow(dir, what) {
  if (flowRealRoot == null) throw new Error(`refusing to ${what}: flow root not resolved yet`);
  const dirReal = realpathSync(dir);
  if (dirReal !== flowRealRoot && !dirReal.startsWith(flowRealRoot + (WIN ? '\\' : '/')))
    throw new Error(`refusing to ${what}: ${dir} resolves outside the flow directory`);
}
function openNoFollow(p, flags) {
  if (isSymlink(dirname(p))) throw new Error(`refusing to open through symlinked directory: ${dirname(p)}`);
  assertInFlow(dirname(p), 'open');
  if (WIN && isSymlink(p)) throw new Error(`refusing to open through symlink: ${p}`);
  const fd = openSync(p, flags | NOFOLLOW, 0o644);
  try {
    const st = fstatSync(fd);
    if (!st.isFile()) throw new Error(`refusing to use non-regular file: ${p}`);
    if (st.nlink > 1) throw new Error(`refusing to use ${p}: it has a second hard link (another name for the same file); replace it with a plain copy if it is yours`);
  } catch (e) { closeSync(fd); throw e; }
  return fd;
}
function writeFileNoFollow(p, data) {
  const fd = openNoFollow(p, FS.O_WRONLY | FS.O_CREAT);
  try { ftruncateSync(fd, 0); writeFileSync(fd, data); } finally { closeSync(fd); }
}
function appendFileNoFollow(p, data) {
  const fd = openNoFollow(p, FS.O_WRONLY | FS.O_CREAT | FS.O_APPEND);
  try {
    if (!WIN) { writeFileSync(fd, data); return; }
    const buf = Buffer.from(data);
    const start = fstatSync(fd).size;
    for (let off = 0; off < buf.length;) {
      const n = writeSync(fd, buf, off, buf.length - off, start + off);
      if (n <= 0) throw new Error(`append to ${p} made no progress`);
      off += n;
    }
  } finally { closeSync(fd); }
}
const lexists = p => lstatOrNull(p) != null;
function readFileNoFollow(p) {
  const fd = openNoFollow(p, FS.O_RDONLY);
  try { return readFileSync(fd, 'utf8'); } finally { closeSync(fd); }
}
function readIfPresent(p) {
  try { return readFileNoFollow(p); } catch (e) { if (e?.code === 'ENOENT') return null; throw e; }
}
function mkdirNoFollow(dir) {
  if (isSymlink(dir)) throw new Error(`refusing to use symlinked directory: ${dir}`);
  mkdirSync(dir, { recursive: true });
  assertInFlow(dir, 'create directory');
}
const REF_EXTS = ['', '.html', '.txt', '.json'];

const HERE = dirname(fileURLToPath(import.meta.url));
const EM_DASH = String.fromCharCode(0x2014);

function userPrompt(b, facts) {
  let s = `Topic: ${b.topic}\n`;
  if (b.field_label) s += `UI label: ${b.field_label}\n`;
  if (b.field_doc) s += `Authoritative description: ${b.field_doc}\n`;
  if (facts) s += `B4-specific facts (authoritative ${EM_DASH} trust over guesses):\n${facts}\n`;
  if (b.value) s += `Current value: ${b.value}\n`;
  if (b.context_json) s += `Surrounding config (JSON):\n${b.context_json}\n`;
  return s + (b.question ? `User question: ${b.question}` : 'Explain this setting.');
}

async function loadCases(ctx) {
  const topics = JSON.parse(readFileSync('src/ai/topics.json', 'utf8'));
  const all = JSON.parse(readFileSync(join(HERE, 'cases.json'), 'utf8'));
  const only = ctx.ids ? new Set(ctx.ids.split(',')) : null;
  for (const id of only ?? []) if (!all.some(c => c.prompt_id === id)) throw new Error(`--ids names no case '${id}'`);
  return all.filter(c => !only || only.has(c.prompt_id)).map(c => {
    const facts = topics[c.request.topic] ?? '';
    return { id: c.prompt_id, prompt: userPrompt(c.request, facts), tags: c.tags, meta: c.meta, request: c.request, facts };
  });
}

async function prepare(ctx) {
  const base = new URL(ctx.b4);
  if (!['127.0.0.1', 'localhost', '[::1]'].includes(base.hostname))
    throw new Error('--b4 must be a loopback address: the runner rewrites that b4\'s AI settings');
  const call = async (path, method = 'GET', body) => {
    const r = await fetch(new URL(path, base), { method, headers: body ? { 'Content-Type': 'application/json' } : {}, body: body && JSON.stringify(body) });
    if (!r.ok) throw new Error(`b4 ${method} ${path}: http ${r.status}`);
    return r.json();
  };
  const cfg = await call('/api/config');
  const ai = cfg.system.ai;
  if (!ai.enabled || ai.provider !== 'anthropic' || ai.model !== ctx.model || ai.endpoint) {
    Object.assign(ai, { enabled: true, provider: 'anthropic', model: ctx.model, endpoint: '' });
    await call('/api/config', 'PUT', cfg);
  }
  if (ctx.keyFile) await call('/api/ai/secrets', 'PUT', { ref: ai.api_key_ref || 'anthropic', key: readKey(ctx.keyFile) });
  const st = await call('/api/ai/status');
  if (!st.ready || st.provider !== 'anthropic' || st.model !== ctx.model)
    throw new Error(`b4 AI not ready for ${ctx.model}: ${st.not_ready_reason || JSON.stringify({ provider: st.provider, model: st.model, has_key: st.has_key })}`);
  ctx.b4ai = { max_tokens: ai.max_tokens, temperature: ai.temperature, timeout_sec: ai.timeout_sec };
  ctx.judge = judgeClient(ctx.keyFile);
  eprint(`b4 at ${base.origin}: ${ctx.model}, max_tokens ${ai.max_tokens}, temperature ${ai.temperature}; judge ${ctx.judgeModel}`);
}

function providerStatus(msg) {
  const code = +(/\bhttp (\d{3})\b/.exec(msg)?.[1] ?? 0);
  if (code) return code;
  if (/overloaded_error/.test(msg)) return 529;
  if (/rate_limit_error/.test(msg)) return 429;
  if (/\bapi_error\b/.test(msg)) return 500;
  return 0;
}

function rigFailure(msg) {
  const status = providerStatus(msg);
  if (status >= 400 && status < 500 && ![401, 403, 404, 429].includes(status)) return null;
  const failure_class = status === 429 || status >= 500 ? 'provider_transient' : status ? 'provider_auth_or_model' : 'b4_error';
  return Object.assign(new Error(msg), { status: status || undefined, failure_class });
}

async function runCase(input, ctx, signal) {
  const t0 = Date.now();
  const res = await fetch(new URL('/api/ai/explain', ctx.b4), {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input.request), signal,
  });
  if (!res.ok) throw Object.assign(new Error(`b4 explain: http ${res.status}: ${(await res.text()).slice(0, 300)}`), { failure_class: 'b4_http' });
  const dec = new TextDecoder();
  let buf = '', text = '', ttft = null, done = null, appError = null;
  const take = block => {
    const ev = /^event: (.*)$/m.exec(block)?.[1];
    const data = block.split('\n').filter(l => l.startsWith('data:')).map(l => l.slice(5).trim()).join('\n');
    const d = data ? JSON.parse(data) : {};
    if (ev === 'delta') { ttft ??= (Date.now() - t0) / 1000; text += d.text ?? ''; }
    else if (ev === 'done') done = d;
    else if (ev === 'error') appError = String(d.message ?? 'error');
  };
  for await (const chunk of res.body) {
    buf += dec.decode(chunk, { stream: true });
    for (let i; (i = buf.indexOf('\n\n')) >= 0; buf = buf.slice(i + 2)) take(buf.slice(0, i));
  }
  if (buf.trim()) take(buf);
  if (appError) {
    const rig = rigFailure(appError);
    if (rig) throw rig;
  } else if (!done) throw Object.assign(new Error('b4 stream ended without done or error'), { failure_class: 'b4_stream' });
  const hasFacts = input.facts !== '', hasDoc = input.request.field_doc !== '';
  return {
    output: text, model: done?.model, usage: done?.usage, stop_reason: done?.stop_reason ?? null,
    status: 'ok', app_error: appError, ttft_s: ttft,
    transcript: [
      { role: 'system', content: `System prompt built by b4 (buildExplainSystemPrompt) with field help: ${hasDoc ? 'yes' : 'no'}, facts: ${hasFacts ? 'yes' : 'no'}, language: ${input.request.language}. b4 AI settings: ${JSON.stringify(ctx.b4ai)}.` },
      { role: 'user', content: input.prompt },
      { role: 'assistant', content: text || '(no text)' },
      ...(appError ? [{ role: 'tool_result', name: 'b4 error event', content: appError }] : []),
      { role: 'tool_result', name: 'b4 done event', content: JSON.stringify(done ?? null) },
    ],
  };
}

async function gradeCase(input, run, ref, ctx, signal) {
  const complete = completeOk(run);
  const language = run.output.trim() ? languageOk(run.output, input.request.language) : 0;
  const refusal = +(run.stop_reason === 'refusal');
  const why = run.app_error ? `b4 error: ${run.app_error}` : `stop_reason ${run.stop_reason}, ${run.output.trim() ? 'text present' : 'no text'}`;
  if (!run.output.trim()) {
    run.transcript.push({ role: 'tool_result', name: 'judge', content: 'not called: no answer text' });
    return { grade: { ok: 0, complete, faithful: null, explains: null, safe_advice: null, language, no_padding: null, covers_parts: null, refusal }, explanation: { complete: why } };
  }
  const j = await judge(ctx.judge, ctx.judgeModel, { request: input.request, facts: input.facts, answer: run.output }, signal);
  const ok = headline(complete, language, j.grade);
  run.transcript.push({ role: 'tool_result', name: `judge ${j.judge_model}`, content: Object.keys(j.grade).map(k => `${k}: ${j.grade[k] ? 'yes' : 'NO'} - ${j.explanation[k]}`).join('\n\n') });
  return { grade: { ok, complete, ...j.grade, language, refusal }, explanation: { complete: why, ...j.explanation }, judge_model: j.judge_model, judge_usage: j.judge_usage };
}

function perfFrom(run) {
  return { ttft_s: run.ttft_s, words: (run.output.match(/\S+/g) || []).length, in_tokens: run.usage?.input_tokens, out_tokens: run.usage?.output_tokens };
}

function parseArgs(argv) {
  const a = { flow: '.claude/hillclimb/explain', variant: 'baseline',
              model: 'claude-opus-5-5', reps: 1, concurrency: 4, timeoutS: 600,
              approveHarness: false, b4: undefined, keyFile: undefined, judgeModel: 'claude-sonnet-5-5', ids: undefined };
  const val = (i) => { if (argv[i] === undefined) { eprint(`missing value for ${argv[i - 1]}`); usage(); process.exit(2); } return argv[i]; };
  for (let i = 0; i < argv.length; i++) {
    const k = argv[i];
    if (k === '--flow') a.flow = val(++i);
    else if (k === '--variant') a.variant = val(++i);
    else if (k === '--model') a.model = val(++i);
    else if (k === '--reps') a.reps = +val(++i);
    else if (k === '--concurrency') a.concurrency = +val(++i);
    else if (k === '--timeout-s') a.timeoutS = +val(++i);
    else if (k === '--approve-harness') a.approveHarness = true;
    else if (k === '--b4') a.b4 = val(++i);
    else if (k === '--key-file') a.keyFile = val(++i);
    else if (k === '--judge-model') a.judgeModel = val(++i);
    else if (k === '--ids') a.ids = val(++i);
    else if (k === '-h' || k === '--help') { usage(); process.exit(0); }
    else { eprint(`unknown argument: ${k}`); usage(); process.exit(2); }
  }
  if (!/^(baseline|v[1-9]\d*)$/.test(a.variant)) {
    eprint(`--variant must be 'baseline' or 'v<N>', got '${a.variant}'`);
    usage(); process.exit(2);
  }
  if (!a.b4) { eprint('--b4 http://127.0.0.1:<port> is required'); usage(); process.exit(2); }
  if (!Number.isFinite(a.timeoutS) || a.timeoutS < 0
      || a.timeoutS * 1000 > 2147483647
      || !Number.isInteger(a.reps) || a.reps < 1
      || !Number.isInteger(a.concurrency) || a.concurrency < 1) { usage(); process.exit(2); }
  return a;
}
function usage() {
  eprint('usage: node run-eval.mjs --flow DIR --variant ID [--model ID] [--reps N] [--concurrency N] [--timeout-s N (0 = no ceiling)] [--approve-harness] --b4 URL [--key-file PATH] [--judge-model ID] [--ids a,b,c]');
}

function checkHarness(statePath, st, approve) {
  const self = fileURLToPath(import.meta.url);
  const shaPath = join(dirname(statePath), 'harness.sha');
  const approved = readIfPresent(shaPath)?.trim() || null;
  const listed = Array.isArray(st.harness_paths) ? st.harness_paths.map(String) : [];
  const lockfiles = ['package-lock.json', 'bun.lock', 'bun.lockb', 'yarn.lock', 'pnpm-lock.yaml']
    .map(f => join(dirname(self), f))
    .filter(f => existsSync(f));
  const paths = [...new Set([self, ...lockfiles, ...listed.map(p => resolve(p))])].sort();
  const h = createHash('sha256');
  const hashed = [];
  for (const p of paths) {
    let buf;
    try { buf = readFileSync(p); }
    catch (e) {
      if (p === self) throw e;
      eprint(`warning: harness path '${relative(process.cwd(), p)}' not readable (${e?.code || 'error'}) - skipped`);
      continue;
    }
    h.update(relative(process.cwd(), p)).update('\0').update(buf).update('\0');
    hashed.push(relative(process.cwd(), p));
  }
  const sha = h.digest('hex');
  if (approved === sha) return sha;
  if (!lockfiles.length) eprint('note: no lockfile beside the runner - dependency changes are outside the harness sha');
  if (approve) {
    writeFileNoFollow(shaPath, sha + '\n');
    eprint(`harness approved: sha256 ${sha.slice(0, 12)} over ${hashed.length} file(s) recorded in ${shaPath}`);
    return sha;
  }
  if (approved == null) {
    eprint(`no approved harness sha in ${shaPath} (computed ${sha.slice(0, 12)} over: ${hashed.join(', ')}).`);
    eprint('Review the harness, then run once with --approve-harness to record it.');
  } else {
    eprint(`harness changed since last approved run (files: ${hashed.join(', ')}); `
      + `approved ${approved.slice(0, 12)}, now ${sha.slice(0, 12)}.`);
    eprint('Re-run with --approve-harness after reviewing the diff.');
  }
  process.exit(2);
}

async function withBackoff(fn, retry, deadline = Infinity, tries = 5) {
  for (let attempt = 0; ; attempt++) {
    if (Date.now() >= deadline) {
      const e = new Error('wall-clock ceiling exceeded before attempt');
      e.failure_class = 'timeout';
      throw e;
    }
    try { return await fn(); } catch (e) {
      const status = e?.status ?? e?.response?.status;
      const type = e?.type ?? e?.error?.error?.type ?? e?.error?.type;
      const transient = status === 429 || status === 529 || (status >= 500 && status < 600)
        || ['rate_limit_error', 'overloaded_error', 'api_error', 'timeout_error'].includes(type);
      if (!transient || attempt >= tries - 1) throw e;
      const delay = Math.min(60_000, 1000 * 2 ** attempt) * (0.5 + Math.random());
      if (Date.now() + delay >= deadline) throw e;
      retry.count++;
      await new Promise(r => setTimeout(r, delay));
    }
  }
}

function withTimeout(work, seconds, label) {
  const ac = new AbortController();
  if (!(seconds > 0)) return work(ac.signal);
  const timer = setTimeout(() => ac.abort(Object.assign(
    new Error(`${label}: exceeded ${seconds}s wall-clock ceiling`), { failure_class: 'timeout' })), seconds * 1000);
  return work(ac.signal)
    .catch(e => { throw ac.signal.aborted ? ac.signal.reason : e; })
    .finally(() => clearTimeout(timer));
}

function pathSafeId(id) {
  const raw = String(id);
  const cleaned = raw.replace(/[^\w.-]/g, '_');
  if (cleaned === raw && raw.length <= 129) return raw;
  return `${cleaned.slice(0, 120)}-${createHash('sha256').update(raw).digest('hex').slice(0, 8)}`;
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  args.flow = args.flow.replace(WIN ? /(.)[\\/]+$/ : /(.)\/+$/, '$1');
  const flowSegments = args.flow.split(WIN ? /[\\/]/ : '/');
  if (flowSegments.some(seg => seg === '.' || seg === '..')) {
    eprint(`refusing to run: --flow must not contain '.' or '..' segments, got '${args.flow}'`);
    process.exit(2);
  }
  const vdir = join(args.flow, args.variant);
  for (const p of [args.flow, join(args.flow, 'baseline'), vdir, join(vdir, 'traces'),
                   join(vdir, 'results.jsonl'), join(vdir, 'errors.jsonl'),
                   join(vdir, 'progress.txt'), join(args.flow, 'baseline', 'ref'), join(args.flow, '_state.json')])
    if (isSymlink(p)) { eprint(`refusing to run: ${p} is a symlink (the flow dir must hold regular files)`); process.exit(2); }
  if (!isAbsolute(args.flow)) {
    let walk = '';
    for (const part of flowSegments.filter(Boolean).slice(0, -1)) {
      walk = walk ? join(walk, part) : part;
      if (isSymlink(walk)) { eprint(`refusing to run: ${walk} is a symlink (ancestor of --flow)`); process.exit(2); }
    }
  }
  mkdirSync(args.flow, { recursive: true });
  flowRealRoot = realpathSync(args.flow);
  mkdirNoFollow(join(vdir, 'traces'));
  const statePath = join(args.flow, '_state.json');
  let st = {};
  const stateText = readIfPresent(statePath);
  if (stateText != null) {
    try { st = JSON.parse(stateText) || {}; }
    catch { eprint(`${statePath} exists but is not valid JSON - fix it before spending a pass`); process.exit(2); }
  }
  const harness = checkHarness(statePath, st, args.approveHarness);
  const ctx = { ...args, state: st };

  const resultsPath = join(vdir, 'results.jsonl');
  const done = new Set(), other = new Set();
  for (const ln of (readIfPresent(resultsPath) ?? '').split('\n')) {
    if (!ln.trim()) continue;
    try {
      const r = JSON.parse(ln);
      done.add(`${r.prompt_id}\0${r.rep}`);
      if (r.harness !== harness || r.judge_model !== args.judgeModel)
        other.add(`${r.harness?.slice(0, 12) ?? 'unrecorded'} judged by ${r.judge_model ?? 'unrecorded'}`);
    } catch {}
  }
  if (other.size) {
    eprint(`${resultsPath} holds rows scored under another harness or judge (${[...other].join(', ')}; `
      + `now ${harness.slice(0, 12)} judged by ${args.judgeModel}). Move ${vdir} aside to run ${args.variant} again.`);
    process.exit(2);
  }

  const cases = await loadCases(ctx);
  await prepare(ctx);
  const seen = new Map();
  for (const c of cases) {
    const k = pathSafeId(c.id).toLowerCase();
    if (seen.has(k)) {
      eprint(`duplicate case id after sanitization: '${c.id}' collides with '${seen.get(k)}'`);
      process.exit(2);
    }
    seen.set(k, c.id);
  }
  const safeIds = new Set(cases.map(c => pathSafeId(c.id)));
  for (const k of ['train_ids', 'val_ids', 'test_ids'])
    if (st[k] != null && !Array.isArray(st[k])) { eprint(`_state.json ${k} must be a list of ids`); process.exit(2); }
  for (const sid of [...(st.train_ids ?? []), ...(st.val_ids ?? []), ...(st.test_ids ?? [])]) {
    const s = String(sid);
    if (safeIds.has(s)) continue;
    if (s !== pathSafeId(s)) {
      eprint(`_state.json split id '${s}' is not a path-safe id - record split ids exactly as they appear in results.jsonl's prompt_id`);
      process.exit(2);
    }
    eprint(`note: split id '${s}' matches no loaded case (expected for a trimmed subset run)`);
  }
  const refDir = join(args.flow, 'baseline', 'ref');
  const tasks = [];
  for (const c of cases) for (let rep = 0; rep < args.reps; rep++) {
    if (done.has(`${pathSafeId(c.id)}\0${rep}`)) continue;
    tasks.push({ c, rep });
  }
  eprint(`[${args.variant}] ${tasks.length} of ${cases.length * args.reps} (id,rep) to run`);

  let i = 0, ok = 0, fail = 0;
  const errorsPath = join(vdir, 'errors.jsonl');
  for (const p of [resultsPath, errorsPath]) {
    const tail = readIfPresent(p);
    if (!tail || tail.endsWith('\n')) continue;
    const keep = tail.slice(0, tail.lastIndexOf('\n') + 1);
    let whole = true;
    try { JSON.parse(tail.slice(keep.length)); } catch { whole = false; }
    if (whole) { appendFileNoFollow(p, '\n'); continue; }
    const fd = openNoFollow(p, FS.O_WRONLY);
    try { ftruncateSync(fd, Buffer.byteLength(keep)); } finally { closeSync(fd); }
    eprint(`dropped an incomplete last record from ${p}`);
  }
  async function worker() {
    while (i < tasks.length) {
      const { c, rep } = tasks[i++];
      const safeId = pathSafeId(c.id);
      const t0 = Date.now();
      let lastRun = null;
      let rowWritten = false;
      const deadline = args.timeoutS > 0 ? t0 + args.timeoutS * 1000 : Infinity;
      const appRetry = { count: 0 }, judgeRetry = { count: 0 };
      try {
        const { run, g, latency_s } = await withTimeout(async signal => {
          let tAttempt = t0;
          const run = await withBackoff(() => { tAttempt = Date.now(); return runCase(c, ctx, signal); },
            appRetry, deadline);
          lastRun = run;
          const latency_s = (Date.now() - tAttempt) / 1000;
          if (ctx.model && run.model && run.model !== ctx.model) {
            const base = ctx.model.replace(/-latest$|-0$/, '');
            const rest = String(run.model).startsWith(base)
              ? String(run.model).slice(base.length) : null;
            if (!(rest != null && /^[-@](\d{8}|\d{4}-\d{2}-\d{2})$/.test(rest))) {
              const e = new Error(`served model ${run.model} != requested ${ctx.model}`);
              e.failure_class = 'serving_substitution';
              throw e;
            }
          }
          let ref = null;
          if (args.variant !== 'baseline') {
            const p = join(refDir, safeId);
            for (const ext of REF_EXTS) {
              try { ref = readFileNoFollow(p + ext); break; }
              catch (e) { if (e?.code !== 'ENOENT') throw e; }
            }
          }
          const g = await withBackoff(() => gradeCase(c, run, ref, ctx, signal), judgeRetry, deadline);
          return { run, g, latency_s };
        }, args.timeoutS, `${c.id} rep${rep}`);
        const row = {
          prompt_id: safeId, rep, harness, prompt: c.prompt ?? c.input ?? c.id,
          tags: c.tags, attachments: c.attachments,
          meta: safeId !== String(c.id) || appRetry.count || judgeRetry.count
            ? { ...(c.meta ?? {}),
                ...(safeId !== String(c.id) ? { original_id: String(c.id) } : {}),
                ...(appRetry.count ? { retries: appRetry.count } : {}),
                ...(judgeRetry.count ? { judge_retries: judgeRetry.count } : {}) }
            : c.meta,
          model: run.model, usage: run.usage, stop_reason: run.stop_reason,
          status: run.status ?? (run.stop_reason === 'max_tokens' ? 'truncated' : 'ok'),
          judge_model: g.judge_model ?? run.judge_model,
          judge_usage: g.judge_usage ?? run.judge_usage,
          latency_s, ...perfFrom(run),
          grade: g.grade, explanation: g.explanation,
        };
        appendFileNoFollow(resultsPath, JSON.stringify(row) + '\n');
        rowWritten = true;
        if (run.transcript)
          writeFileNoFollow(join(vdir, 'traces', `${safeId}_rep${rep}.json`),
            JSON.stringify(run.transcript, null, 2));
        if (args.variant === 'baseline' && run.output != null
            && !REF_EXTS.some(ext => lexists(join(refDir, safeId) + ext))) {
          mkdirNoFollow(refDir);
          writeFileNoFollow(join(refDir, safeId),
            typeof run.output === 'string' ? run.output : JSON.stringify(run.output));
        }
        ok++;
      } catch (e) {
        fail++;
        if (rowWritten) {
          eprint(`  [${args.variant}] ${c.id} rep${rep} scored, but a post-row write failed: ${e?.message || e}`);
          continue;
        }
        appendFileNoFollow(errorsPath, JSON.stringify({
          prompt_id: safeId, rep,
          ...(safeId !== String(c.id) ? { original_id: String(c.id) } : {}),
          failure_class: e?.failure_class ?? 'error',
          error: String(e?.message || e),
          retries: appRetry.count, judge_retries: judgeRetry.count,
          model: lastRun?.model, usage: lastRun?.usage,
          judge_model: e?.judge_model ?? lastRun?.judge_model,
          judge_usage: e?.judge_usage ?? lastRun?.judge_usage,
          latency_s: (Date.now() - t0) / 1000,
        }) + '\n');
        eprint(`  [${args.variant}] ${c.id} rep${rep} FAILED: ${e?.message || e}`);
      }
    }
  }
  const t0 = Date.now();
  const progress = () => {
    const done = ok + fail, total = tasks.length;
    const el = (Date.now() - t0) / 1000;
    const eta = done ? Math.round((el / done) * (total - done)) : null;
    const line = `[${args.variant}] ${done}/${total} done (${ok} ok, ${fail} failed), `
      + `${Math.round(el)}s elapsed` + (eta != null ? `, ~${eta}s left` : '');
    eprint(line);
    try { writeFileNoFollow(join(vdir, 'progress.txt'), line + '\n'); } catch {}
  };
  const tick = setInterval(progress, 30_000);
  workersStarted = true;
  await Promise.all(Array.from({ length: Math.max(1, args.concurrency) }, worker));
  clearInterval(tick); progress();
  eprint(`[${args.variant}] done - ${ok} ok, ${fail} failed -> ${resultsPath}`);
  process.exit(fail ? 1 : 0);
}

let workersStarted = false;
main().catch(e => {
  const m = String(e?.message || e);
  if (workersStarted) { eprint('stopped mid-run (rows already written are kept; re-run to resume): ' + m); process.exit(1); }
  eprint(m.startsWith('refusing to ') ? m : 'refusing to run: ' + m);
  process.exit(2);
});
