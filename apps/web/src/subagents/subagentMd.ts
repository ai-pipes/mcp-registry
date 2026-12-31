import { stringify } from 'yaml';
import { isSlug } from '@/artifacts/kinds.ts';
import { MAX_SUBAGENT_MD_BYTES } from '@/editor/limits.ts';
import { parseFrontMatterYaml, splitFrontMatter } from '@/lib/frontMatter.ts';
import { codePoints, utf8Size } from '@/lib/text.ts';
import { strings } from '@/strings.ts';

// The server's SUBAGENT.md rules (`internal/modules/artifacts/domain/kind_subagent.go`,
// `frontmatter.go`), copied here rather than into `packages/contracts` (Controller call 8). The
// server stays the authority; the messages (`strings.subagentEditor.refusals`) are its wording.
export const SUBAGENT_MODELS = ['inherit', 'sonnet', 'opus', 'haiku'] as const;
export const BUILTIN_TOOL = /^[A-Z][A-Za-z0-9]*$/;
export const MCP_TOOL = /^mcp__[A-Za-z0-9_-]+__[A-Za-z0-9_-]+$/;
export { MAX_SUBAGENT_MD_BYTES };
export const MAX_SUBAGENT_SKILLS = 20;
/** In characters as the server counts them: code points (Go runes). */
export const MAX_DESCRIPTION = 1024;
const r = strings.subagentEditor.refusals;
const KNOWN_KEYS = new Set(['name', 'description', 'tools', 'model', 'skills']);

export type SubagentModel = (typeof SUBAGENT_MODELS)[number];

/** The fields of a `SUBAGENT.md` the form edits; `tools: null` means "inherit all tools". */
export type SubagentForm = {
  name: string;
  description: string;
  model: SubagentModel;
  tools: string[] | null;
  skills: string[];
  body: string;
};

export type ParsedSubagentForm = { ok: true; value: SubagentForm } | { ok: false; error: string };

export const isSubagentModel = (v: unknown): v is SubagentModel =>
  SUBAGENT_MODELS.some((m) => m === v);

/** A tool name the server accepts: a built-in (`Read`) or an MCP tool (`mcp__server__tool`). */
export const isToolName = (name: string): boolean => BUILTIN_TOOL.test(name) || MCP_TOOL.test(name);

const isRecord = (v: unknown): v is Record<string, unknown> =>
  typeof v === 'object' && v !== null && !Array.isArray(v);

const fail = (error: string): ParsedSubagentForm => ({ ok: false, error });

/**
 * The entries of a comma-separated string as the server splits them (`Read, Grep`): split on
 * commas, spaces around each entry trimmed; a blank string has none. An empty entry (`Read,,Grep`,
 * a trailing comma) is kept as `''` for the caller to refuse.
 */
export function splitCommaList(text: string): string[] {
  if (text.trim() === '') return [];
  return text.split(',').map((entry) => entry.trim());
}

/**
 * A list of unique strings, or the refusal. Either form Claude Code's agent files use: a YAML
 * list, or one comma-separated string (see `splitCommaList`).
 */
function stringList(v: unknown, field: string): string[] | string {
  let list: string[];
  if (typeof v === 'string') {
    list = splitCommaList(v);
    if (list.includes('')) return r.emptyEntry(field);
  } else if (Array.isArray(v) && v.every((x): x is string => typeof x === 'string')) {
    list = v;
  } else {
    return r.notStringList(field);
  }
  if (new Set(list).size !== list.length) return r.duplicates(field);
  return list;
}

const nonBlank = (v: unknown): v is string => typeof v === 'string' && v.trim() !== '';

/** An empty form for a subagent named `name`. */
export function emptySubagentForm(name: string): SubagentForm {
  return { name, description: '', model: 'inherit', tools: null, skills: [], body: '' };
}

/** `SUBAGENT.md` text of a form: the frontmatter values double-quoted, the body verbatim. */
export function serializeSubagentForm(form: SubagentForm): string {
  const meta: Record<string, unknown> = { name: form.name, description: form.description };
  if (form.tools !== null) meta['tools'] = form.tools;
  if (form.model !== 'inherit') meta['model'] = form.model;
  if (form.skills.length > 0) meta['skills'] = form.skills;
  // Every string double-quoted: the server's yaml.v3 reads more plain scalars as numbers than
  // this package does (`0b101`, `0B1`, `1_000`, see `goReadsAsString`).
  const yaml = stringify(meta, {
    lineWidth: 0,
    defaultStringType: 'QUOTE_DOUBLE',
    defaultKeyType: 'PLAIN',
  });
  return `---\n${yaml}---\n${form.body}`;
}

/**
 * Reads `SUBAGENT.md` into the form, refusing what the server would refuse. With `partial` (the
 * editor's form, which shows the fields), a blank or missing name or description is let through: the
 * server refuses it on save. So are a description that is too long and an empty list of tools: the
 * form says that itself, and a draft of it opens as the form again.
 */
export function parseSubagentForm(
  text: string,
  { partial = false }: { partial?: boolean } = {},
): ParsedSubagentForm {
  if (utf8Size(text) > MAX_SUBAGENT_MD_BYTES) {
    return fail(r.tooLarge(MAX_SUBAGENT_MD_BYTES));
  }
  const split = splitFrontMatter(text);
  if (!split) return fail(r.noFrontMatter);
  const parsed = parseFrontMatterYaml(split.yaml);
  if (!parsed.ok) return fail(r.badYaml(parsed.line));
  let { data } = parsed;
  data ??= {};
  if (!isRecord(data)) return fail(r.notMapping);
  const meta = data;

  // The server names the first unknown key in sorted order.
  const unknown = Object.keys(meta)
    .filter((k) => !KNOWN_KEYS.has(k))
    .toSorted()[0];
  if (unknown !== undefined) return fail(r.unknownKey(unknown));

  const accepted = (v: unknown): v is string => typeof v === 'string' && (partial || nonBlank(v));
  const name = partial && meta['name'] === undefined ? '' : meta['name'];
  const description = partial && meta['description'] === undefined ? '' : meta['description'];
  if (!accepted(name)) return fail(r.blank('name'));
  if (!accepted(description)) return fail(r.blank('description'));
  // Characters as the server counts them: code points (Go runes).
  if (!partial && codePoints(description) > MAX_DESCRIPTION) {
    return fail(r.descriptionTooLong(MAX_DESCRIPTION));
  }

  let tools: string[] | null = null;
  if ('tools' in meta) {
    const list = stringList(meta['tools'], 'tools');
    if (typeof list === 'string') return fail(list);
    if (!partial && list.length === 0) return fail(r.noTools);
    const bad = list.find((tool) => !isToolName(tool));
    if (bad !== undefined) return fail(r.badTool(bad));
    tools = list;
  }

  let model: SubagentModel = 'inherit';
  if ('model' in meta) {
    if (!isSubagentModel(meta['model'])) {
      return fail(r.badModel(SUBAGENT_MODELS.join(', ')));
    }
    model = meta['model'];
  }

  let skills: string[] = [];
  if ('skills' in meta) {
    const list = stringList(meta['skills'], 'skills');
    if (typeof list === 'string') return fail(list);
    if (list.length > MAX_SUBAGENT_SKILLS) {
      return fail(r.tooManySkills(MAX_SUBAGENT_SKILLS));
    }
    const bad = list.find((s) => !isSlug(s));
    if (bad !== undefined) return fail(r.badSkill(bad));
    skills = list;
  }

  return { ok: true, value: { name, description, model, tools, skills, body: split.body } };
}
