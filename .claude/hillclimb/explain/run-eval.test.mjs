import { test } from 'node:test';
import assert from 'node:assert/strict';
import http from 'node:http';
import { spawn } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const HERE = dirname(fileURLToPath(import.meta.url));
const ROOT = join(HERE, '..', '..', '..');
const IDS = 'tcp-wssize-window,dns-strict,mss-clamp';

const body = req => new Promise(r => { let b = ''; req.on('data', c => b += c); req.on('end', () => r(b)); });

function serve(t, handler) {
  const srv = http.createServer(handler);
  t.after(() => { srv.closeAllConnections(); srv.close(); });
  return new Promise(r => srv.listen(0, '127.0.0.1', () => r(srv.address().port)));
}

function fakeB4(t) {
  let cfg = { system: { ai: { enabled: false, provider: '', model: '', endpoint: '', api_key_ref: '', max_tokens: 4096, temperature: 0, timeout_sec: 120 } } };
  let hasKey = false;
  return serve(t, async (req, res) => {
    const b = await body(req);
    if (req.url === '/api/config' && req.method === 'PUT') { cfg = JSON.parse(b); return res.end('{}'); }
    if (req.url === '/api/config') return res.end(JSON.stringify(cfg));
    if (req.url === '/api/ai/secrets') { hasKey = !!JSON.parse(b).key; return res.end('{}'); }
    if (req.url === '/api/ai/status') {
      const a = cfg.system.ai;
      return res.end(JSON.stringify({ ready: a.enabled && hasKey, provider: a.provider, model: a.model, has_key: hasKey }));
    }
    if (req.url === '/api/ai/explain') {
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      res.write(`event: delta\ndata: ${JSON.stringify({ text: 'An answer.' })}\n\n`);
      return res.end(`event: done\ndata: ${JSON.stringify({ model: 'claude-opus-5-5', stop_reason: 'end_turn', usage: { input_tokens: 900, output_tokens: 50 } })}\n\n`);
    }
    res.writeHead(404); res.end('{}');
  });
}

function fakeJudge(t, { hang }) {
  const calls = { open: 0, peak: 0 };
  const port = serve(t, async (req, res) => {
    calls.open++;
    calls.peak = Math.max(calls.peak, calls.open);
    res.once('close', () => calls.open--);
    await body(req);
    if (hang) return;
    const verdicts = Object.fromEntries(['faithful', 'explains', 'safe_advice', 'no_padding', 'covers_parts']
      .map(k => [k, { reason: 'fake', verdict: true }]));
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({
      id: 'msg_fake', type: 'message', role: 'assistant', model: 'claude-sonnet-5-5', stop_reason: 'end_turn', stop_sequence: null,
      usage: { input_tokens: 1500, output_tokens: 300 }, content: [{ type: 'text', text: JSON.stringify(verdicts) }],
    }));
  });
  return { port, calls };
}

function flowDir(t, extraHarness = []) {
  const dir = mkdtempSync(join(tmpdir(), 'b4-eval-test-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const flow = join(dir, 'flow');
  const state = JSON.parse(readFileSync(join(HERE, '_state.json'), 'utf8'));
  state.harness_paths = [...state.harness_paths, ...extraHarness];
  mkdirSync(flow);
  writeFileSync(join(flow, '_state.json'), JSON.stringify(state));
  writeFileSync(join(dir, 'key'), 'sk-fake\n', { mode: 0o600 });
  return { dir, flow, key: join(dir, 'key') };
}

function runEval(f, b4Port, judgePort, extra) {
  return new Promise(resolve => {
    const p = spawn(process.execPath, [join(HERE, 'run-eval.mjs'), '--flow', f.flow, '--b4', `http://127.0.0.1:${b4Port}`,
      '--key-file', f.key, '--ids', IDS, ...extra],
    { cwd: ROOT, env: { ...process.env, ANTHROPIC_BASE_URL: `http://127.0.0.1:${judgePort}` } });
    let err = '';
    p.stderr.on('data', d => err += d);
    p.on('close', code => resolve({ code, err }));
  });
}

const jsonl = p => readFileSync(p, 'utf8').trim().split('\n').map(l => JSON.parse(l));

test('a case past its ceiling cancels its judge request before the worker takes the next case', async t => {
  const f = flowDir(t);
  const b4 = await fakeB4(t);
  const judge = fakeJudge(t, { hang: true });
  const r = await runEval(f, b4, await judge.port, ['--concurrency', '1', '--timeout-s', '1', '--approve-harness']);
  assert.equal(r.code, 1, r.err);
  assert.deepEqual(jsonl(join(f.flow, 'baseline', 'errors.jsonl')).map(e => e.failure_class), ['timeout', 'timeout', 'timeout']);
  assert.equal(judge.calls.peak, 1);
});
