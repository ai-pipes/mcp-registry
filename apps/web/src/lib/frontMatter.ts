import { parse } from 'yaml';

/** The YAML front matter is metadata (shown in the header), not part of the rendered text. */
export function withoutFrontMatter(md: string): string {
  return md.replace(/^---\r?\n[\s\S]*?\r?\n---[ \t]*(\r?\n|$)/, '');
}

const BLOCK = /^\uFEFF?---\r?\n([\s\S]*?)\r?\n---[ \t]*(\r?\n|$)/;

/** The `name` string of the front matter; null when there is none or it does not parse. */
export function frontMatterName(md: string): string | null {
  const yaml = BLOCK.exec(md)?.[1];
  if (yaml === undefined) return null;
  try {
    const data: unknown = parse(yaml);
    if (typeof data !== 'object' || data === null || !('name' in data)) return null;
    return typeof data.name === 'string' ? data.name : null;
  } catch {
    return null;
  }
}
