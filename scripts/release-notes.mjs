// Release notes: `node scripts/release-notes.mjs <version> <owner/repo>` prints the GitHub Release
// text of a version: its dated section of CHANGELOG.md (`## [<version>] - YYYY-MM-DD`, up to the
// next `## [` heading, sub-headings included), then the commands that verify its images (the core,
// and from 2.5.0 the enterprise image), then from 3.0.0 a "Client CLI" block: the release assets of
// the skills-registry binaries (make cli-dist), how to check them (checksums and the build
// provenance attestation, gh attestation verify) and how to log in. The images are named in lower
// case, as the registry requires; `-R` keeps the repository as given.
// `--rehearsal <owner/repo>` (every non-tag workflow run) takes the version from the VERSION file
// and its dated section, or while it is not dated yet its staged `## [<version>] - Unreleased`
// section, else the `## [Unreleased]` one.
// Exit codes: 0 printed, 1 no such section or an empty one, 2 missing arguments.
import { readFileSync } from 'node:fs';

const [arg, repo] = process.argv.slice(2);
if (!arg || !repo) {
  console.error('usage: node scripts/release-notes.mjs <version> | --rehearsal <owner/repo>');
  process.exit(2);
}

const changelog = readFileSync(new URL('../CHANGELOG.md', import.meta.url), 'utf8');
const escape = (text) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

// section returns the lines under the first heading the pattern matches, up to the next `## [`.
function section(pattern) {
  const lines = changelog.split('\n');
  const start = lines.findIndex((line) => pattern.test(line));
  if (start < 0) {
    return null;
  }
  const rest = lines.slice(start + 1);
  const end = rest.findIndex((line) => line.startsWith('## ['));
  return (end < 0 ? rest : rest.slice(0, end)).join('\n').trim();
}

const rehearsal = arg === '--rehearsal';
const version = rehearsal
  ? readFileSync(new URL('../VERSION', import.meta.url), 'utf8').trim()
  : arg;
const dated = new RegExp(`^## \\[${escape(version)}\\] - \\d{4}-\\d{2}-\\d{2}\\s*$`);
let body = section(dated);
if (body === null && rehearsal) {
  body =
    section(new RegExp(`^## \\[${escape(version)}\\] - Unreleased\\s*$`)) ??
    section(/^## \[Unreleased\]\s*$/);
}
if (body === null) {
  console.error(`CHANGELOG.md has no dated entry for ${version}`);
  process.exit(1);
}
if (body === '') {
  console.error(`CHANGELOG.md has no notes for ${version}`);
  process.exit(1);
}

const [major, minor] = version.split('.').map(Number);
const images = [`ghcr.io/${repo.toLowerCase()}`];
if (major > 2 || (major === 2 && minor >= 5)) {
  images.push(`ghcr.io/${repo.toLowerCase()}-ee`);
}
const fence = '```';
const verify = images
  .map(
    (image) => `${fence}bash
cosign verify ${image}:${version} \\
  --certificate-identity-regexp '^https://github.com/${repo}/\\.github/workflows/release\\.yml@refs/tags/v' \\
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

gh attestation verify oci://${image}:${version} -R ${repo}
gh attestation verify oci://${image}:${version} -R ${repo} \\
  --predicate-type https://spdx.dev/Document/v2.3
${fence}`,
  )
  .join('\n\n');

const cli =
  major >= 3
    ? `

## Client CLI

The \`skills-registry\` client CLI is attached to this release as one static binary per platform (README, section "Client CLI"):

- \`skills-registry-linux-amd64\`, \`skills-registry-linux-arm64\`
- \`skills-registry-darwin-amd64\`, \`skills-registry-darwin-arm64\`
- \`skills-registry-windows-amd64.exe\`, \`skills-registry-windows-arm64.exe\`

\`SHA256SUMS\` holds their checksums (and that of \`NOTICES\`, the licences of the Go modules they link). Each binary and \`SHA256SUMS\` carry a build provenance attestation from this repository's release workflow at this tag, which \`gh attestation verify\` checks. Download the binary for your platform and \`SHA256SUMS\` into one directory, then:

${fence}bash
sha256sum -c SHA256SUMS --ignore-missing   # macOS: shasum -a 256 -c SHA256SUMS --ignore-missing
gh attestation verify skills-registry-<os>-<arch> -R ${repo} --source-ref refs/tags/v${version}
chmod +x skills-registry-<os>-<arch> && mv skills-registry-<os>-<arch> ~/.local/bin/skills-registry
skills-registry login <PUBLIC_URL>          # with an sk_ token from the Tokens page (My agents in the menu)
${fence}`
    : '';

console.log(`${body}

## Verify the images

Signed by this repository's release workflow, with build provenance and an SPDX SBOM attached (README, section "Verifying the image"):

${verify}${cli}`);
