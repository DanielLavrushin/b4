# Settings explainer eval

Measures the answers b4 gives to `POST /api/ai/explain`, the request behind **Ask AI** on a setting. `cases.json` holds 40 settings as the UI sends them, about 2/3 in English and 1/3 in Russian. A local b4 answers each one, and a judge model grades the answer on atomic checks: not cut off, faithful to the setting's facts in `src/ai/topics.json`, explains the setting, safe advice, right language, no padding, and covers what the setting does, when to change it and its pitfalls. A case passes (`ok`) when it is not cut off, is in the right language, is faithful, explains the setting and gives safe advice.

## Run

From the repository root:

```sh
npm ci --prefix .claude/hillclimb/explain
toolkit/wt-run --no-ui --reset <worktree>
node .claude/hillclimb/explain/run-eval.mjs --variant baseline --b4 http://127.0.0.1:<port> --key-file <file> --reps 2
node .claude/hillclimb/explain/review.mjs .claude/hillclimb/explain baseline
```

- `--b4` must be a loopback address. The runner turns AI on in that b4's config (provider anthropic, the model under test) and stores the key from `--key-file` in its secret store. The key file must be a regular file with mode 600. `curl -X DELETE 'http://127.0.0.1:<port>/api/ai/secrets?ref=anthropic'` removes the key afterwards.
- The judge uses the same key file, or the `ant auth login` sign-in when none is given.
- Variants are named `baseline`, `v1`, `v2` and so on. The first line of `<variant>/change.md` says what the variant changed.
- One variant, 80 answers and 80 judge calls, costs about $2.50 with claude-opus-5-5 answering and claude-sonnet-5-5 judging.
- `review.mjs <flow> <variant> <other>` adds the paired per-case difference from `<other>`.

## Harness approval

The runner hashes itself, `grade.mjs`, `cases.json`, `src/ai/topics.json` and its lockfile, and refuses to run when the hash differs from the approved one in `harness.sha`, which git ignores. The first run on a checkout, and the first run after any of those files changes, needs `--approve-harness`. Results from before and after a harness change, or from another judge model, are not comparable, so every row records the harness sha and the judge model: the runner refuses to resume a variant scored under another harness or judge, and `review.mjs` warns when the two variants it compares differ. Move the variant's folder aside to run it again, the baseline first.

## Cases

`cases.json` is frozen, so runs stay comparable while the UI texts and the facts change. To rebuild it from the current tree:

```sh
node .claude/hillclimb/explain/extract_sites.mjs . > /tmp/sites.json
node .claude/hillclimb/explain/build_cases.mjs . /tmp/sites.json
```

`cases.spec.json` picks the settings, their language and the value each case shows. `build_cases.mjs` fills in the label and help text from `en.json` and `ru.json`, and writes `cases.json` and a readable `cases.md`. A rebuild changes the harness hash.
