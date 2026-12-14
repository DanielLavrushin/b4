---
name: b4-mcp
description: Add or change a tool, description, schema, topic text or write guard in b4's own MCP server (src/http/handler/mcp.go and mcp_write.go, the corpus in src/ai/topics.json) - within the tools/list byte budget, the limits real AI clients enforce (LM Studio, OpenAI and Azure, Gemini CLI, VS Code), the write guards, and the switch texts. Also how a session connects to the MCP server of a local b4 or a test box with toolkit/b4-mcp.mjs. Use before touching any MCP tool, its input or output struct, its annotations, an MCP-facing message, or the writable paths, and when a running b4 should be inspected or driven over MCP.
---

# b4's MCP server

b4 serves MCP at `/api/mcp`, off by default behind `system.web_server.mcp.enabled` and its own
token. The tools are spread over `src/http/handler/mcp*.go`; the read tools are the ones
annotated `mcpReadOnly`. Writes sit behind a second switch, `allow_writes`, with their guards in
`mcp_write.go`, and the tools that fetch a site or run a Discovery search sit behind "Allow
active probes". Each switch changes the tool list a client sees.

## The byte budget

`TestToolsListStaysWithinContextBudget` caps the whole `tools/list` answer, output schemas
included: 18,471 bytes with the default switches, 32,676 with writes and probes on. Small local
models get it in every request. Both caps grew by 560 bytes on 2026-11-28 for
`b4_blocked_addresses`, a tool the owner asked for, after the trims found elsewhere came to
about 60 bytes; the full surface was then 27 bytes short of its cap, so new tool text needs a
trim somewhere else. The test logs
the current size; run it before and after a change. `toolkit/b4-mcp.mjs tools <server>` lists
each tool's size as a running b4 serves it, to find the widest:

```sh
go -C src test ./http/handler -run 'TestToolsListStaysWithinContextBudget' -count=1 -v
```

## What clients enforce

| Client | Limit | Guard |
| --- | --- | --- |
| LM Studio | Every input schema has `properties`, even an empty one; one tool without it fails the whole chat request. | `TestToolInputSchemasAlwaysListProperties` |
| OpenAI, Azure | A tool description over 1,024 characters is rejected with a 400. | `TestToolDescriptionsFitOpenAILimit` |
| Gemini CLI | Adds a boolean `wait_for_previous` to every tool and sends it; b4's closed schemas would reject it, so a middleware strips only that key. Keep it. | `mcpWaitForPrevious` |
| VS Code | Prefixes tool names with the server title cut to 13 characters. | none |
| go-sdk | Validates every tool's output against its inferred output schema and fails the call on a mismatch. | the tool tests |

Schemas are objects, never booleans (`TestToolSchemasAreObjectsNotBooleans`). Changing an output
field breaks TypeScript-SDK clients that cached the old `tools/list` across a b4 upgrade, so
prefer adding fields to renaming them.

## Writing tool text

- AI-facing messages that point at a switch name its place through `mcpSwitchWhere`: "in
  b4's own web interface (Settings -> Integrations -> MCP server), not in the AI app or the
  IDE". A model otherwise tells the user to look in the wrong program.
- b4 runs go-sdk in stateless mode, which never sends `tools/list_changed`. A tool added by a
  switch appears only when the client lists tools again, usually on reconnect; a withdrawn one
  answers with go-sdk's bare `unknown tool`. Messages about a switch say that.
- `src/ai/topics.json` answers `b4_get_topic` and the UI's "Ask AI to explain". Models treat it
  as authoritative, so every sentence is checked against the code, and a false one is a bug
  to fix like any other.
- Annotations tell the truth: a tool marked `readOnlyHint` changes nothing, not even
  temporarily (`TestToolAnnotationsMatchWhatRepeatedCallsDo`).
- Input fields carry `jsonschema:"..."` descriptions that name an example and the tool that
  lists accepted values, the way `b4_set_config_value`'s `path` points at
  `b4_list_writable_paths`.

## Write guards

- Only the subtrees in `mcpWritableRoots` can be written: sets, `system.mtproto`,
  `system.socks5`, `system.logging`. Anything else is refused with a reason from
  `mcpDeniedPathHint`.
- A field tagged `mcp:"deny"` is refused even inside those roots: credentials, `expose`
  switches, anything that opens a port or that an AI must not change. The MCP server's own
  settings are never writable, so an AI cannot widen its own permissions.
- A write that would open a port to the internet, or run the SOCKS5 server without a password
  or an allowed source list, is refused over MCP; the reply says it can be made in the web
  interface.
- A string with a fixed set of values that `config.Validate` does not enforce goes into
  `mcpEnums`, so the tool can list it and refuse anything else.
- Every write reports the value read back after the save. `changed: false` means b4 did not
  accept it.

## Domain checks

`b4_check_domain` must not count relation `covers` (a set lists only a subdomain) as coverage:
an ad-block set listing `ads.youtube.com` would make `youtube.com` read as covered. Matching
costs entries times name length on big sets, so names over 253 bytes are ignored and each set
entry is parsed once.

## Connect to a running b4

`toolkit/b4-mcp.mjs call <server> <tool> '<json>'` needs no MCP client set up beforehand, and it
reaches a tool a deploy just added, which an AI app's open session sees only after it reconnects.
`<server>` is one of:

- **A box**, by its name in `make boxes`. `yes` in its MCP column means its file sets
  `B4_MCP_ENDPOINT` (the full address, `/api/mcp` included) and `B4_MCP_TOKEN`, so the session may
  connect. The script reads the token itself: never print it or put it on a command line. A
  box's b4 can be shared, so treat it as someone else's.
- **An `http(s)` address**, with the token in the `B4_MCP_TOKEN` environment variable. This suits
  a local b4: run the b4-ui skill's recipe for a b4 without a router, with
  `"mcp":{"enabled":true,"token":"..."}` under `web_server`. It processes no traffic, so it shows
  tools and configuration, not whether a strategy works.
- **A name from `.mcp.json`** at the repository root, or from `--config <file>`.

MCP is switched on, and its token replaced, without a restart: `POST /api/mcp/generate-token`
returns a fresh token, and `PUT /api/config` saves it under `system.web_server.mcp`. Send back
the whole `GET /api/config` answer with only that block changed and its `revision` kept: the
blank web password in it means unchanged, and b4 refuses a stale revision instead of overwriting
a newer change. On a box this is a one-time setup, done when asked.

- The token never crosses a public network over plain HTTP. A box's endpoint is HTTPS, or
  `http://127.0.0.1:<port>/api/mcp` through an SSH tunnel
  (`ssh -N -L <port>:127.0.0.1:<web port> ...`) with a local port no other box uses: `restore`
  knows a server only by its address. The script refuses a box's plain `http://` address unless
  it is loopback or private.
- `allow_writes` and `allow_active_probes` stay off. When a task needs one, switch it on for the
  test and off again afterwards.
- Around a write test, `snap <server> <file>` before and `restore <server> <file>` after put the
  configuration back through `b4_revert_last_change` and list each change undone.

## Verify

`go -C src test ./http/handler -count=1` covers the guards above. Then call the changed tool on
a running b4. `toolkit/b4-mcp.mjs --help` has the rest; `/b4-check` for everything else.
