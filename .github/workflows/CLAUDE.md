# Workflows

Release steps for the maintainer are in `CONTRIBUTING.md`, "Releasing".

## Everywhere

- Every `uses:` is pinned as `owner/repo@<40-hex SHA> # v<version>` (a test checks).
- The jobs of `ci.yml` are required checks of `main` by name: renaming one needs a change of the branch protection by the owner.
- CodeQL runs as GitHub's default setup, so there is no file for it here.

## `visual.yml`

- It only compares the screenshots and never writes one: a new picture comes from a developer, approved by the owner.
- It has no cache and no secrets, and is not a required check until the owner makes it one.

## `release.yml`

`compat/release_workflow_test.go` pins its structure, with a table of mutations; change both together.

- **Test first, then publish the same thing.** Every image and architecture is built and tested natively (no emulation), rebuilt from the cache, pushed by digest and refused unless its layers and configuration equal the tested ones. Only then is a manifest list tagged. A cache miss that rebuilds a layer differently stops the release: re-run all jobs.
- **Least privilege.** Only the publishing jobs hold a write permission, only `publish` and `attest-cli` an OIDC token, and `github-release` only `contents: write`. They run on a tag push alone. Nothing outside them mentions a secret or the workflow token.
- **Any other event is a rehearsal** that cannot publish and works for forks. Signing and attestation are proven only by a real tag.
- Signatures, SBOM and attestations are of the list digest, never of a tag.
- Moving tags (`latest`, `3`, `3.0`) only move forward (`scripts/release-tags.mjs`). A published version tag is never moved.
- The core and `-ee` legs of `publish` are independent, but both wait for every `push-digest` leg. If signing fails, the image is already public: re-run the failed job.
- A new package on ghcr.io starts private: the owner makes it public once.
- The licence label is set in the metadata step too, or GitHub's detection would override the Dockerfile's.
- The GitHub Release never exists without its assets: a new one is created with them, a re-run uploads before it publishes.
- The client CLI's binaries are attested, not cosign-signed.
- `helm-cluster` and `helm-failover` are not required checks.
