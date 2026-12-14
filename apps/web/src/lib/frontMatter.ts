import { parseDocument, visit } from 'yaml';

/**
 * Splits the `---` front matter block off a Markdown file the way the server does
 * (`SplitFrontmatter` in `internal/modules/artifacts/domain/frontmatter.go`): a leading BOM is
 * dropped and CRLF becomes LF; the block may be empty and the body may be missing. Null when the
 * text has no such block.
 */
export function splitFrontMatter(text: string): { yaml: string; body: string } | null {
  const normalized = text.replace(/^﻿/, '').replaceAll('\r\n', '\n');
  const match = /^---\n(?:([\s\S]*?)\n)?---(?:\n([\s\S]*))?$/.exec(normalized);
  return match ? { yaml: match[1] ?? '', body: match[2] ?? '' } : null;
}

/** The YAML front matter is metadata (shown in the header), not part of the rendered text. */
export function withoutFrontMatter(md: string): string {
  return splitFrontMatter(md)?.body ?? md;
}

// The server decodes front matter with go.yaml.in/yaml/v3, whose plain scalars resolve to
// numbers and booleans more often than YAML 1.2 (the `yaml` package): underscores are dropped
// before `strconv.ParseInt(s, 0, 64)` (so `0b101`, `0B1`, `0O17`, `0X1F`, `017`, `1_000` are
// ints), and `yamlStyleFloat` / `ParseFloat` read floats (`1_0.5`, `.5_0`). See `resolve()` in
// yaml.v3 resolve.go. Timestamps stay text in the server's decoder.
const GO_SPECIAL = new Set([
  '',
  '~',
  'null',
  'Null',
  'NULL',
  'true',
  'True',
  'TRUE',
  'false',
  'False',
  'FALSE',
  '.nan',
  '.NaN',
  '.NAN',
  '.inf',
  '.Inf',
  '.INF',
  '+.inf',
  '+.Inf',
  '+.INF',
  '-.inf',
  '-.Inf',
  '-.INF',
]);
const GO_INT = /^[-+]?(0[bB][01]+|0[oO][0-7]+|0[xX][0-9a-fA-F]+|0[0-7]*|[1-9][0-9]*)$/;
const GO_FLOAT = /^[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?$/;
const GO_DOT_FLOAT = /^\.[0-9]+(_+[0-9]+)*([eE][-+]?[0-9]+)?$/;

/**
 * Whether the server reads `s`, written as a plain (unquoted) YAML scalar, as a string. A
 * number too large for an int is counted as not a string (the server refuses it either way, or
 * reads it as a float).
 */
export function goReadsAsString(s: string): boolean {
  if (GO_SPECIAL.has(s)) return false;
  const first = s.charAt(0);
  if (first === '.') return !GO_DOT_FLOAT.test(s);
  if (!/[0-9+-]/.test(first)) return true;
  const plain = s.replaceAll('_', '');
  return !GO_INT.test(plain) && !GO_FLOAT.test(plain);
}

/** `s` as a YAML scalar the server reads as this string: double-quoted only when needed. */
export function yamlString(s: string): string {
  return goReadsAsString(s) && /^[a-z0-9][a-z0-9-]*$/.test(s) ? s : JSON.stringify(s);
}

/**
 * Parses front matter YAML as the server sees it: a plain scalar the server would read as a
 * number or boolean is `null` here (never the string the `yaml` package makes of it), so a check
 * for a string fails as the server's does. `line` (1-based) tells where the YAML is broken.
 */
export function parseFrontMatterYaml(
  yaml: string,
): { ok: true; data: unknown } | { ok: false; line: number | undefined } {
  const doc = parseDocument(yaml);
  const error = doc.errors[0];
  if (error) return { ok: false, line: error.linePos?.[0].line };
  visit(doc, {
    Scalar(key, node) {
      if (key === 'key') return;
      if (node.type === 'PLAIN' && typeof node.value === 'string' && !goReadsAsString(node.value)) {
        node.value = null;
      }
    },
  });
  return { ok: true, data: doc.toJS() };
}

/** The `name` string of the front matter; null when there is none or it does not parse. */
export function frontMatterName(md: string): string | null {
  const split = splitFrontMatter(md);
  if (!split) return null;
  const parsed = parseFrontMatterYaml(split.yaml);
  if (!parsed.ok) return null;
  const { data } = parsed;
  if (typeof data !== 'object' || data === null || !('name' in data)) return null;
  return typeof data.name === 'string' ? data.name : null;
}
