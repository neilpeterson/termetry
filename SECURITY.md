# Security policy

## Reporting a vulnerability

Please report security problems privately, not in a public issue or pull request. Use the private advisory form: <https://github.com/neilpeterson/termetry/security/advisories/new> (or this repository's **Security** tab, then **Report a vulnerability**). Only the maintainer can read the report.

Include what you found, how to reproduce it, and what an attacker could do with it.

## What happens next

1. **Acknowledge.** You get a reply within a week, saying whether the report is accepted as a security issue and what happens next.
2. **Fix.** The fix is worked on privately in the advisory, and you're kept up to date on its progress and the expected release date.
3. **Publish.** Once the fix is released, the advisory is published (with a CVE where one applies), crediting you unless you'd rather not be named.

Please keep the problem private until the advisory is published.

## What's in scope

termetry makes two promises, and anything that breaks either is a security issue:

- **Read-only.** termetry never changes the systems it reads, whatever the signed-in user's role allows. A way to make it write, delete or run an action against Azure (or any other source) is in scope. For SQL Server, which has no HTTP guard, termetry checks that each query is a single `SELECT`, and the database's permissions are the guarantee (sign in with `db_datareader`); a way past that check is still in scope.
- **No credentials.** termetry never asks for, stores, caches or logs a password, key, token or connection string; sign-in belongs to other tools (`az login` and the like). A way to make termetry leak or persist one, in the dashboard file, settings, the cache, the history or the audit log, is in scope.

Also in scope: a dashboard file or query result that makes termetry run code or read files it shouldn't.

Out of scope: problems in Azure, the Azure CLI or other tools termetry relies on (report those to their owners), and what a signed-in user can already see with their own access.

## Verifying a release

Every release's `checksums.txt` is signed by the release workflow with [cosign](https://docs.sigstore.dev/) keyless signing (no key exists), and every archive has GitHub build provenance. Download the archive, `checksums.txt` and `checksums.txt.sigstore.json` from the release, then:

```bash
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json --certificate-oidc-issuer https://token.actions.githubusercontent.com --certificate-identity-regexp '^https://github.com/neilpeterson/termetry/\.github/workflows/release\.yml@refs/tags/v'
```

```bash
sha256sum --ignore-missing -c checksums.txt
```

```bash
gh attestation verify termetry_0.1.0_linux_amd64.tar.gz --repo neilpeterson/termetry
```

Each archive also has an SBOM (`<archive>.sbom.json`) listing what's built into it.

## Supported versions

Fixes go into the latest release only.
