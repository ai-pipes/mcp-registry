import type { ArtifactKind } from '@mcp/contracts';
import { memo, useMemo, type ComponentProps } from 'react';
import ReactMarkdown, { type Components } from 'react-markdown';
import { Link } from 'react-router';
import rehypeSanitize from 'rehype-sanitize';
import remarkGfm from 'remark-gfm';
import { fileUrl } from '@/api/artifacts.ts';
import { parsePath } from '@/editor/paths.ts';
import { splitHidden } from '@/lib/hiddenText.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { HIDDEN_MARK_CLASS } from './VisibleText.tsx';

const SAFE_SCHEME = /^(https?|mailto):$/i;
// A scheme is letters/digits/+.- before the first ':' that comes before any '/', '?' or '#'.
const SCHEME = /^([a-z][a-z\d+.-]*:)/i;

/** Spaces and control characters go before the scheme is read, the way browsers do. */
const compact = (url: string) => url.replace(/[\s\p{Cc}]/gu, '');

/**
 * Lets through `http:`, `https:`, `mailto:` and relative URLs; anything else (`javascript:`,
 * `data:`, `vbscript:`…) becomes an empty string.
 */
function safeUrl(url: string): string {
  const scheme = SCHEME.exec(compact(url))?.[1];
  if (scheme === undefined) return url; // relative: path, ?query or #fragment
  return SAFE_SCHEME.test(scheme) ? url : '';
}

/** rehype-sanitize's default `clobberPrefix`: every id in the output starts with it. */
const ID_PREFIX = 'user-content-';

/** An in-page `#fragment` targets the prefixed id (footnotes, back-references). */
function fragmentHref(href: string): string {
  return href.startsWith(`#${ID_PREFIX}`) ? href : `#${ID_PREFIX}${href.slice(1)}`;
}

/** `http(s):` and protocol-relative `//host` links leave the registry. */
function isExternal(href: string | undefined): boolean {
  return href !== undefined && /^(https?:)?\/\//i.test(href);
}

/** Not empty, not `/…` (absolute or protocol-relative), not `#…`, no scheme. */
function isRelative(url: unknown): url is string {
  return (
    typeof url === 'string' &&
    url !== '' &&
    !url.startsWith('/') &&
    !url.startsWith('#') &&
    !SCHEME.test(compact(url))
  );
}

/**
 * A link or image URL relative to the file the Markdown is in (`dir`, its folder; '' at the root),
 * resolved to a file path: `./` and `../` are applied, `?query` and `#fragment` dropped, segments
 * percent-decoded, the result held to the editor's path rules (`parsePath`). `undefined` when it
 * escapes the artifact root or names no file the artifact could hold.
 */
function relativePath(url: string, dir: string): string | undefined {
  const raw = url.split(/[?#]/, 1)[0] ?? '';
  const out = dir === '' ? [] : dir.split('/');
  for (const segment of raw.split('/')) {
    let name: string;
    try {
      name = decodeURIComponent(segment);
    } catch {
      return undefined;
    }
    if (name === '' || name === '.') continue;
    if (name === '..') {
      if (out.pop() === undefined) return undefined;
      continue;
    }
    if (name.includes('/') || name.includes('\\')) return undefined;
    out.push(name);
  }
  if (out.length === 0) return undefined;
  const parsed = parsePath(out.join('/'));
  return 'path' in parsed ? parsed.path : undefined;
}

/** The artifact whose files relative links open and relative images load. */
interface MarkdownFiles {
  kind: ArtifactKind;
  slug: string;
  /** The version images are read from; omitted for the current one. */
  version?: number | undefined;
  /** The folder of the file the Markdown is in ('' or omitted at the root). */
  dir?: string | undefined;
  /** An old version is viewed: relative links keep `&version=`; otherwise they open the current one. */
  pinVersion?: boolean | undefined;
}

type NodeProps<T extends 'a' | 'img'> = ComponentProps<T> & { node?: unknown };

function makeComponents(files: MarkdownFiles | undefined): Components {
  function Anchor({ node: _node, href, children, ...props }: NodeProps<'a'>) {
    // An unsafe URL `safeUrl` emptied (or an empty one) links nowhere: plain text.
    if (href === undefined || href === '') return <span>{children}</span>;
    if (isExternal(href)) {
      return (
        <a {...props} href={href} target="_blank" rel="noopener noreferrer">
          {children}
        </a>
      );
    }
    if (href.startsWith('#')) {
      return (
        <a {...props} href={fragmentHref(href)}>
          {children}
        </a>
      );
    }
    if (!isRelative(href)) {
      // mailto: (absolute same-origin paths too).
      return (
        <a {...props} href={href}>
          {children}
        </a>
      );
    }
    const path = files === undefined ? undefined : relativePath(href, files.dir ?? '');
    if (files === undefined || path === undefined) return <span>{children}</span>;
    const encoded = path.split('/').map(encodeURIComponent).join('/');
    const version =
      files.pinVersion === true && files.version !== undefined ? `&version=${files.version}` : '';
    return (
      <Link {...props} to={`?file=${encoded}${version}`}>
        {children}
      </Link>
    );
  }

  /**
   * Only an image of the artifact itself (same origin, through the file API) gets a `src`; an
   * external, absolute or `data:` one would be blocked by the CSP (and report a violation), so
   * it keeps only its alt text.
   */
  function Image({ node: _node, src, alt, ...props }: NodeProps<'img'>) {
    const path =
      files !== undefined && isRelative(src) ? relativePath(src, files.dir ?? '') : undefined;
    return (
      <img
        {...props}
        src={
          files === undefined || path === undefined
            ? undefined
            : fileUrl(files.kind, files.slug, path, files.version)
        }
        alt={alt}
      />
    );
  }

  return { a: Anchor, img: Image };
}

interface HastNode {
  type: string;
  value?: string;
  children?: HastNode[];
}

/** Shows hidden characters as code points, as `VisibleText` does; runs on the sanitized tree. */
function rehypeShowHidden() {
  const visit = (node: HastNode): void => {
    if (node.children === undefined) return;
    node.children = node.children.flatMap((child): HastNode[] => {
      if (child.type !== 'text' || child.value === undefined) {
        visit(child);
        return [child];
      }
      const parts = splitHidden(child.value);
      if (parts.every((p) => typeof p === 'string')) return [child];
      return parts.map((part) =>
        typeof part === 'string'
          ? { type: 'text', value: part }
          : {
              type: 'element',
              tagName: 'mark',
              properties: { className: [HIDDEN_MARK_CLASS], title: strings.checks.hiddenCharacter },
              children: [{ type: 'text', value: part.hidden }],
            },
      );
    });
  };
  return visit;
}

interface MarkdownProps {
  /** Untrusted Markdown (a SKILL.md, a subagent prompt). */
  source: string;
  /**
   * The artifact the Markdown belongs to: relative links open its files in the page
   * (`?file=…`), relative images load them. Without it relative links and images are inert.
   */
  files?: MarkdownFiles | undefined;
  className?: string;
}

/**
 * Renders untrusted Markdown: GFM, sanitized with the default `rehype-sanitize` (GitHub) schema,
 * raw HTML never parsed (no `rehype-raw`), URLs through `safeUrl`, external links open in a new
 * tab with `rel="noopener noreferrer"`; a relative URL resolves against the file's folder and is
 * dropped when it escapes the artifact root.
 * Styles: `.prose` in global.css.
 */
export const Markdown = memo(function Markdown({ source, files, className }: MarkdownProps) {
  const { kind, slug, version, dir, pinVersion } = files ?? {};
  const components = useMemo(
    () =>
      makeComponents(
        kind === undefined || slug === undefined
          ? undefined
          : { kind, slug, version, dir, pinVersion },
      ),
    [kind, slug, version, dir, pinVersion],
  );
  return (
    <div className={cn('prose', className)}>
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        rehypePlugins={[rehypeSanitize, rehypeShowHidden]}
        // rehype-sanitize prefixes every id with `user-content-` (fragment hrefs follow in
        // Anchor); a footnote prefix here as well would double it.
        remarkRehypeOptions={{ clobberPrefix: '' }}
        urlTransform={safeUrl}
        components={components}
      >
        {source}
      </ReactMarkdown>
    </div>
  );
});
