# b4 Companion

Browser extension for [b4](https://github.com/DanielLavrushin/b4). It lists the sites whose requests failed on the open page, adds them to a b4 set and runs Discovery for them over b4's API. One source tree builds the Chromium and the Firefox package.

## Build

Requirements: Node.js 22 and pnpm 10, on Linux or macOS with `zip`.

From the repository root:

```sh
pnpm install --frozen-lockfile
pnpm -C extensions/browser build           # Chromium: extensions/browser/dist
pnpm -C extensions/browser build:firefox   # Firefox: extensions/browser/dist-firefox
```

`manifest.json` is the Chromium manifest. The Firefox build replaces its `background` key and adds the keys in `manifest.firefox.json`. The version comes from `package.json`.

To load a build without a store: in Chromium, open `chrome://extensions`, turn on Developer mode and pick **Load unpacked** with the `dist` folder; in Firefox, open `about:debugging`, **This Firefox**, **Load Temporary Add-on** and pick `dist-firefox/manifest.json`.

## Packages for the stores

```sh
pnpm -C extensions/browser package
```

writes three files to `extensions/browser/out/`:

- `b4-companion-<version>-chromium.zip`: Chrome Web Store and Microsoft Edge Add-ons.
- `b4-companion-<version>-firefox.zip`: addons.mozilla.org.
- `b4-companion-<version>-source.zip`: the source addons.mozilla.org asks for. Unpacked into an empty folder, the build commands above give the same `dist-firefox` files.

## Releasing a version

The **Extension Release** workflow (`.github/workflows/extension-release.yml`) builds and publishes a version. The extension has its own version, independent of b4: new features bump the minor version, fixes alone the patch.

1. In `CHANGELOG.md`, rename `## [Unreleased]` to `## [x.y.z] - YYYY-MM-DD`, add an empty `## [Unreleased]` above it, and merge to `main`.
2. Run **Extension Release** on `main` with the version `x.y.z` and the stores to publish to.

The workflow refuses any branch but `main`, and a version with no `## [x.y.z]` heading in `CHANGELOG.md`. It runs the type check and the tests, builds the three zips with that version, keeps them and the release notes as the run's artifact for 30 days, and submits them to the ticked stores. Each store reviews a version before its users get it, and refuses a version that is not higher than the published one. The version in `package.json` is only for local builds.

### Store setup

Neither the Chrome Web Store nor Edge Add-ons can create an extension through its API, so the first version goes to every store by hand: run the workflow with no store ticked, download the zips from the run, and upload them with the store listing (description, screenshots, privacy policy link). After that, the workflow needs these repository secrets and variables:

| Store | Secrets | Variables |
| --- | --- | --- |
| [Chrome Web Store](https://developer.chrome.com/docs/webstore/service-accounts) | `CWS_SERVICE_ACCOUNT_KEY`: the JSON key of a Google Cloud service account whose project has the Chrome Web Store API enabled and which is added to the publisher in the Developer Dashboard | `CWS_PUBLISHER_ID`, `CWS_EXTENSION_ID` |
| [Microsoft Edge Add-ons](https://learn.microsoft.com/en-us/microsoft-edge/extensions/update/api/using-addons-api) | `EDGE_API_KEY`, `EDGE_CLIENT_ID` from **Publish API** in Partner Center; the key expires and is renewed there | `EDGE_PRODUCT_ID` |
| [addons.mozilla.org](https://addons.mozilla.org/developers/addon/api/key/) | `AMO_API_KEY`, `AMO_API_SECRET`: the JWT issuer and secret | none |

Extension versions get no GitHub release and no git tag in this repository. The installer and the router's update check read this repository's releases as b4 versions, and the hub build stamps itself with the nearest tag.

## Tests

```sh
pnpm -C extensions/browser test
pnpm -C extensions/browser typecheck
```
