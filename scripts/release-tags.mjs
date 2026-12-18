// Moving image tags: `<tag list> | node scripts/release-tags.mjs <version>` decides which of the
// moving tags a release of <version> (X.Y.Z) takes, from the repository's release tags on stdin
// (one per line, as `git tag -l` or the second column of `git ls-remote --tags` prints them:
// `v1.2.3` or `refs/tags/v1.2.3`; peeled `^{}` lines and tags that are not vX.Y.Z are ignored).
// Prints three lines for $GITHUB_OUTPUT:
//   latest=true|false  the version is the highest release of all;
//   major=true|false   it is the highest release of its major (the tag X);
//   minor=true|false   it is the highest release of its major.minor (the tag X.Y).
// So a tag only ever moves forward: a 2.6.3 cut from release/2.x after 3.0.0 takes 2 and 2.6 but
// never latest, and a re-run of an older release moves nothing back. The list must hold v<version>
// itself (the tag being released), so an empty or failed listing is refused, never read as "no
// newer release".
// Exit codes: 0 decided, 1 the version is not X.Y.Z or the list lacks its tag, 2 no version given.
import { readFileSync } from 'node:fs';

const version = process.argv[2];
if (version === undefined || version === '') {
  console.error('usage: <tag list> | node scripts/release-tags.mjs <version>');
  process.exit(2);
}
const plain = /^(\d+)\.(\d+)\.(\d+)$/;
const parse = (text) => {
  const m = plain.exec(text);
  return m === null ? null : m.slice(1, 4).map(Number);
};
const own = parse(version);
if (own === null) {
  console.error(`version ${version} is not X.Y.Z: a pre-release takes no moving tag`);
  process.exit(1);
}

const released = readFileSync(0, 'utf8')
  .split('\n')
  .map((line) => line.trim().replace(/^refs\/tags\//, ''))
  .filter((tag) => tag.startsWith('v') && !tag.endsWith('^{}'))
  .map((tag) => parse(tag.slice(1)))
  .filter((v) => v !== null);
const same = (a, b) => a.every((n, i) => n === b[i]);
if (!released.some((v) => same(v, own))) {
  console.error(`the tag list lacks v${version}: cannot tell whether a newer release exists`);
  process.exit(1);
}

const compare = (a, b) => a[0] - b[0] || a[1] - b[1] || a[2] - b[2];
// highest reports whether no release in the series (those sharing the first `depth` numbers with
// the version) is above it.
const highest = (depth) =>
  released
    .filter((v) => v.slice(0, depth).every((n, i) => n === own[i]))
    .every((v) => compare(v, own) <= 0);

console.log(`latest=${highest(0)}`);
console.log(`major=${highest(1)}`);
console.log(`minor=${highest(2)}`);
