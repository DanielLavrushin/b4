# Contributing to b4

Bug reports and pull requests are welcome.

- **Bugs:** open an issue with the bug report form. Attach a trace (**Logs** page, **Start trace**, reproduce, stop and download) or the output of `install.sh --sysinfo`.
- **Security problems:** report them privately as described in [SECURITY.md](SECURITY.md), not in a public issue.
- **Larger changes:** open an issue first so the approach can be agreed before the work starts.

## Repository layout

| Path | What |
| --- | --- |
| `src/` | The Go module root (`src/go.mod`). Run Go commands with `go -C src` or from inside `src/`. |
| `src/http/ui/` | The web UI (React, MUI, vite). It is built into `dist/` and embedded into the binary. |
| `installer/` | The parts of `install.sh`. `install.sh` itself is generated. |
| `hub/` | The community hub service, a separate Go module with its own changelog. |
| `extensions/browser/` | The b4 Companion browser extension, released on its own. |
| `docs/` | The documentation site (Docusaurus). English pages are under `docs/docs/`, Russian ones under `docs/i18n/ru/docusaurus-plugin-content-docs/current/`. |

## Build and test

Requires Go 1.25.14, Node 22 and pnpm 10. Run `pnpm install` once from the repository root.

```sh
make build-ui                # the web UI; run it before a Go build that must ship the current UI
make build VERSION=1.0.1     # b4 for this machine into out/; the build refuses the default VERSION 1.0.0
go -C src test ./...         # Go tests
make test-netns              # firewall and routing tests in a private network namespace (needs unprivileged user namespaces)
make hub-test                # hub tests
```

UI checks, from `src/http/ui/`:

```sh
npx tsc --noEmit                 # type check
pnpm test                        # helper tests
pnpm exec oxlint --type-aware    # lint without rewriting files
```

A pull request gets only CodeQL's security analysis; tests, type checks and lint do not run on it. Run the ones for the parts you changed before you open one, and say in the pull request which ones you ran. Run `make test-netns` for any change in `src/tables`, `src/tproxy` or `src/tun`. A change to the parsers of network data in `src/sni`, `src/quic` or `src/dns` also gets a run of their fuzz targets (`Fuzz*` in each package's `fuzz_test.go`), for example `go -C src test ./dns/ -run '^$' -fuzz FuzzMessage -fuzztime 60s`. Repeat the run with `GOARCH=386` in front: half of the release targets are 32-bit, and a length that overflows `int` there passes on amd64.

## Rules

Reviews check these:

- **No comments in source code**, in Go, TypeScript or shell: no line, block or doc comments and no TODOs. Explanations go into the pull request description or the commit message.
- **POSIX shell on the router.** Everything in `installer/` and anything that runs on a router must work with busybox `sh`: no bashisms, no `grep -P`, no `\s` or `\d` (use `[[:space:]]` and `[[:digit:]]`), no `od`, `hexdump` or `xxd`. After editing `installer/`, run `make build-installer` and commit the regenerated `install.sh`.
- **All languages together.** Web UI strings go into `en.json`, `ru.json` and `tr.json` in `src/http/ui/src/i18n/`, and strings of the browser extension into the same three languages in `extensions/browser/public/_locales/`. The hub console, the docs and the changelog are in English and Russian only. A docs page and its Russian mirror change in the same pull request.
- **Changelog.** A change users notice gets an entry under `## [Unreleased]` in both `changelog.md` and `changelog_ru.md`, in the [Keep a Changelog](https://keepachangelog.com/) format. Hub changes go into `hub/CHANGELOG.md` and extension changes into `extensions/browser/CHANGELOG.md`, English only. Installer-only changes need no entry.
- **Config defaults.** The config file leaves out values equal to their defaults, so a new setting needs a Go zero value that matches its default. New booleans default to `false`.
- **Docs** follow [docs/STYLE.md](docs/STYLE.md).
- **Go code** is formatted with `gofmt`.

Pull request titles follow [Conventional Commits](https://www.conventionalcommits.org/): `fix(dns): ...`, `feat(ui): ...`, `docs(mikrotik): ...`. The title becomes the commit message when the pull request is merged.

## License

Contributions are accepted under the project's license, [GPL-3.0](LICENSE).
