# Security policy

## Reporting a vulnerability

Report vulnerabilities privately through GitHub: open the [Security tab](https://github.com/DanielLavrushin/b4/security) and click **Report a vulnerability**, or go straight to the [new advisory form](https://github.com/DanielLavrushin/b4/security/advisories/new). Do not open a public issue, pull request or discussion for it.

Include:

- the b4 version (`b4 --version`, also shown in the web interface) and the platform it runs on
- what an attacker can do and from where: the LAN, the internet, or only with access to the web interface
- steps or a proof of concept that reproduce it

The report stays private until a fix is released. The advisory then credits the reporter unless they ask not to be named.

## Supported versions

Fixes go into the next release. Only the latest release is supported; see [Updating and uninstalling](readme.md#updating-and-uninstalling) in the readme.

## Verifying a release

Each release archive has a SHA-256 checksum on the release page. Archives of releases after 1.95.2 also have a signed build provenance attestation that ties them to the release workflow in this repository. With the [GitHub CLI](https://cli.github.com/):

```sh
gh attestation verify b4-linux-arm64.tar.gz --repo DanielLavrushin/b4
```

## Scope

In scope: the b4 service and its web interface, REST API and MCP server, the installer (`install.sh`), the Docker image, the community hub in `hub/` and the b4 Companion browser extension.

Not a vulnerability: a bypass strategy that stops working on a particular network. Report that as a regular issue.
