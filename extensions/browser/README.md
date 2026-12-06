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

The **Extension Release** workflow (`.github/workflows/extension-release.yml`) builds a version and submits it to the stores. The extension has its own version, independent of b4: new features bump the minor version, fixes alone the patch. Extension versions get no GitHub release and no git tag in this repository: the installer and the router's update check read this repository's releases as b4 versions, and the hub build stamps itself with the nearest tag.

The workflow refuses any branch but `main`, and a version with no `## [x.y.z]` heading in `CHANGELOG.md`. It runs the type check and the tests, builds the three zips with that version, keeps them and `notes.txt` (the version's changelog block) as the run's artifact for 30 days, and submits them to the ticked stores. Each store reviews a version before its users get it, and refuses a version that is not higher than the published one. The version in `package.json` is only for local builds.

### First version

The Chrome Web Store and Edge Add-ons APIs only update an extension that already exists in the store, so the first version is created in each store by hand.

1. In `CHANGELOG.md`, rename `## [Unreleased]` to `## [x.y.z] - YYYY-MM-DD` and merge to `main`. GitHub lists a manually started workflow only once its file is on `main`.
2. In **Actions**, open **Extension Release**, click **Run workflow**, pick `main`, enter the version and untick all three stores.
3. When the run finishes, download its artifact `b4-companion-x.y.z` and unzip it.
4. Chrome Web Store: register at the [Developer Dashboard](https://chrome.google.com/webstore/devconsole) (one-time fee, 2-step verification on the Google account), click **Add new item** and upload `b4-companion-x.y.z-chromium.zip`. Fill in the **Store Listing**, **Privacy** and **Distribution** tabs, then click **Submit for Review**.
5. Microsoft Edge Add-ons: register in [Partner Center](https://partner.microsoft.com/dashboard/microsoftedge/overview), click **Create new extension** and upload the same chromium zip. Fill in availability, properties, privacy and the store listing, then submit.
6. addons.mozilla.org: in the [Developer Hub](https://addons.mozilla.org/developers/), click **Submit a New Add-on**, choose **On this site** and upload `b4-companion-x.y.z-firefox.zip`. Answer **Yes** to the source code question and upload `b4-companion-x.y.z-source.zip`. Fill in the name, summary, description and categories, paste `notes.txt` as the release notes, then submit.

Every store asks for a privacy policy link: <https://docs.b4core.app/docs/advanced/companion-privacy> (Russian: <https://docs.b4core.app/ru/docs/advanced/companion-privacy>). The page goes live when the docs site deploys from `main`.

### Connecting the stores to the workflow

Once each store has the extension, add these under **Settings, Secrets and variables, Actions**:

| Store | Secrets | Variables |
| --- | --- | --- |
| [Chrome Web Store](https://developer.chrome.com/docs/webstore/service-accounts) | `CWS_SERVICE_ACCOUNT_KEY`: the JSON key of a Google Cloud service account whose project has the Chrome Web Store API enabled and which is added to the publisher in the Developer Dashboard | `CWS_PUBLISHER_ID` (Developer Dashboard, publisher settings), `CWS_EXTENSION_ID` (the item's 32-character id) |
| [Microsoft Edge Add-ons](https://learn.microsoft.com/en-us/microsoft-edge/extensions/update/api/using-addons-api) | `EDGE_API_KEY`, `EDGE_CLIENT_ID` from **Publish API** in Partner Center; the key expires and is renewed there | `EDGE_PRODUCT_ID` (the extension's overview page in Partner Center) |
| [addons.mozilla.org](https://addons.mozilla.org/developers/addon/api/key/) | `AMO_API_KEY`, `AMO_API_SECRET`: the JWT issuer and secret | none |

### Every later version

1. In `CHANGELOG.md`, rename `## [Unreleased]` to `## [x.y.z] - YYYY-MM-DD`, add an empty `## [Unreleased]` above it, and merge to `main`.
2. Run **Extension Release** on `main` with the version and all three stores ticked.

## Tests

```sh
pnpm -C extensions/browser test
pnpm -C extensions/browser typecheck
```
