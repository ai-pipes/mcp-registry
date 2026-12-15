import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vite-plus/test';
import { fileUrl } from '@/api/artifacts.ts';
import { renderWithApp } from '../../test/setup.ts';
import { Markdown } from './Markdown.tsx';

const skill = { kind: 'skill', slug: 'x', version: 2 } as const;

const hostile = `
# Title

<script>alert(1)</script>

<iframe src="https://evil.example"></iframe>

<img src="x" onerror="alert(1)">

<a href="javascript:alert(1)" onclick="alert(1)">raw link</a>

<style>body { display: none }</style>

![img](javascript:alert(1))
`;

/** The href of the link named `name`. */
const hrefOf = (name: string) => screen.getByRole('link', { name }).getAttribute('href');

/** Every element of the rendered tree, the container included. */
function allElements(root: HTMLElement): Element[] {
  return [root, ...root.querySelectorAll('*')];
}

describe('<Markdown>', () => {
  it('drops raw HTML and scripts', () => {
    renderWithApp(
      <Markdown source={'<script>alert(1)</script><img src=x onerror=alert(1)>\n\n**ok**'} />,
    );
    expect(document.querySelector('script')).toBeNull();
    expect(document.querySelector('img[onerror]')).toBeNull();
    expect(screen.getByText('ok').tagName).toBe('STRONG');
  });

  it('shows hidden characters as code points, written as they are or as entities', () => {
    const { container } = renderWithApp(
      <Markdown source={'run \u202Ethis **now\u200B** `a\u200Bb` &#8238;'} />,
    );
    expect([...container.querySelectorAll('mark.hidden-char')].map((m) => m.textContent)).toEqual([
      'U+202E',
      'U+200B',
      'U+200B',
      'U+202E',
    ]);
    expect(container.textContent).not.toMatch(/[\u202E\u200B]/u);
  });

  it('renders hostile markdown without scripts, frames, styles, handlers or unsafe URLs', () => {
    const { container } = renderWithApp(<Markdown source={hostile} files={skill} />);
    expect(container.querySelector('h1')?.textContent).toBe('Title');
    expect(container.querySelector('script, iframe, object, embed, style')).toBeNull();
    for (const el of allElements(container)) {
      for (const attr of el.attributes) {
        expect(attr.name.toLowerCase().startsWith('on'), `${el.tagName} ${attr.name}`).toBe(false);
        if (attr.name === 'href' || attr.name === 'src') {
          expect(attr.value.trim().toLowerCase()).not.toMatch(/^(javascript|vbscript|data):/);
        }
      }
    }
  });

  it.each([
    '[n](<javascript:alert(1)>)',
    '[n](<JaVaScRiPt:alert(1)>)',
    '[n](java&#10;script:x)',
    '[n](<\tjava\tscript:x>)',
    '[n](<data:text/html,x>)',
    '[n](<vbscript:x>)',
    // The default sanitize schema and react-markdown allow these; only safeUrl refuses them.
    '[n](irc://h/x)',
    '[n](ircs://h)',
    '[n](xmpp:a@b)',
  ])('an unsafe link %j renders as plain text', (source) => {
    const { container } = renderWithApp(<Markdown source={source} files={skill} />);
    expect(container.textContent).toBe('n');
    expect(container.querySelector('a')).toBeNull();
    expect(container.querySelector('span')?.textContent).toBe('n');
  });

  it('footnote references and back-references point at existing ids', () => {
    const { container } = renderWithApp(<Markdown source={'Text[^1]\n\n[^1]: Note.'} />);
    const ref = container.querySelector<HTMLAnchorElement>('a[data-footnote-ref]');
    const back = container.querySelector<HTMLAnchorElement>('a[data-footnote-backref]');
    expect(ref).not.toBeNull();
    expect(back).not.toBeNull();
    const target = (a: HTMLAnchorElement | null) =>
      container.querySelector(`[id="${a?.getAttribute('href')?.slice(1) ?? ''}"]`);
    expect(target(ref)?.textContent).toContain('Note.');
    expect(target(back)).toBe(ref);
  });

  it('external links open in a new tab without opener', () => {
    renderWithApp(
      <Markdown source="[web](https://example.com/a) [pr](//example.org/x)" files={skill} />,
    );
    for (const name of ['web', 'pr']) {
      const a = screen.getByRole('link', { name });
      expect(a.getAttribute('target')).toBe('_blank');
      expect(a.getAttribute('rel')).toBe('noopener noreferrer');
    }
    expect(screen.getByRole('link', { name: 'web' }).getAttribute('href')).toBe(
      'https://example.com/a',
    );
  });

  it('keeps mailto; an in-page anchor targets the sanitized (prefixed) id', () => {
    renderWithApp(<Markdown source="[mail](mailto:a@example.com) [anchor](#usage)" />);
    const mail = screen.getByRole('link', { name: 'mail' });
    expect(mail.getAttribute('href')).toBe('mailto:a@example.com');
    expect(mail.getAttribute('target')).toBeNull();
    expect(screen.getByRole('link', { name: 'anchor' }).getAttribute('href')).toBe(
      '#user-content-usage',
    );
  });

  it('renders GFM tables and task lists', () => {
    const { container } = renderWithApp(
      <Markdown source={'| a | b |\n| - | - |\n| 1 | 2 |\n\n- [x] done\n'} />,
    );
    expect(container.querySelectorAll('table td')).toHaveLength(2);
    expect(container.querySelector('input[type="checkbox"]')).not.toBeNull();
  });

  it('a relative link opens the file in the page, on the current version without pinning it', () => {
    renderWithApp(<Markdown source="[n](refs/a%20b.md)" files={skill} />);
    expect(screen.getByRole('link', { name: 'n' }).getAttribute('href')).toBe(
      '/?file=refs/a%20b.md',
    );
  });

  it('on an old version a relative link keeps that version', () => {
    renderWithApp(<Markdown source="[n](refs/a.md)" files={{ ...skill, pinVersion: true }} />);
    expect(screen.getByRole('link', { name: 'n' }).getAttribute('href')).toBe(
      '/?file=refs/a.md&version=2',
    );
  });

  it("resolves relative links and images against the file's folder, never above the root", () => {
    const { container } = renderWithApp(
      <Markdown
        source={[
          '[same](b.md)',
          '[dot](./c/d.md)',
          '[up](../SKILL.md)',
          '[deep](../../x.md)',
          '![img](img/a.png)',
          '![upimg](../logo.png)',
          '![out](../../logo.png)',
        ].join(' ')}
        files={{ ...skill, dir: 'references' }}
      />,
    );
    expect(hrefOf('same')).toBe('/?file=references/b.md');
    expect(hrefOf('dot')).toBe('/?file=references/c/d.md');
    expect(hrefOf('up')).toBe('/?file=SKILL.md');
    expect(screen.queryByRole('link', { name: 'deep' })).toBeNull();
    const srcs = [...container.querySelectorAll('img')].map((i) => i.getAttribute('src'));
    expect(srcs).toEqual([
      fileUrl('skill', 'x', 'references/img/a.png', 2),
      fileUrl('skill', 'x', 'logo.png', 2),
      null,
    ]);
  });

  it('resolves ./ and ../ against the skill root, drops query and fragment, encodes segments', () => {
    renderWithApp(
      <Markdown
        source="[b](./references/../refs/y.md#part) [c](a%20b/%D0%BC.md?x=1) [d](q/%23%3F%25%26%2B.md)"
        files={{ kind: 'skill', slug: 'x' }}
      />,
      { route: '/skills/x' },
    );
    expect(screen.getByRole('link', { name: 'b' }).getAttribute('href')).toBe(
      '/skills/x?file=refs/y.md',
    );
    expect(screen.getByRole('link', { name: 'c' }).getAttribute('href')).toBe(
      `/skills/x?file=a%20b/${encodeURIComponent('м')}.md`,
    );
    expect(screen.getByRole('link', { name: 'd' }).getAttribute('href')).toBe(
      '/skills/x?file=q/%23%3F%25%26%2B.md',
    );
  });

  it('a link escaping the skill root is inert', () => {
    const { container } = renderWithApp(
      <Markdown source="[up](../../etc/passwd) [root](..) [bad](%E0%A4%A)" files={skill} />,
    );
    expect(screen.queryByRole('link')).toBeNull();
    expect(container.textContent).toContain('up');
    expect(container.textContent).toContain('root');
    expect(container.textContent).toContain('bad');
  });

  it('relative links without files are inert', () => {
    const { container } = renderWithApp(<Markdown source="[n](refs/a.md)" />);
    expect(screen.queryByRole('link')).toBeNull();
    expect(container.textContent).toContain('n');
  });

  it('a relative image loads from the file API', () => {
    const { container } = renderWithApp(
      <Markdown source="![logo](img/a.png) ![sp](assets/my%20logo.png)" files={skill} />,
    );
    const srcs = [...container.querySelectorAll('img')].map((i) => i.getAttribute('src'));
    expect(srcs).toEqual([
      fileUrl('skill', 'x', 'img/a.png', 2),
      fileUrl('skill', 'x', 'assets/my logo.png', 2),
    ]);
  });

  it('external, absolute, data: and escaping images render without src, alt kept', () => {
    const { container } = renderWithApp(
      <Markdown
        source={[
          '![web](https://example.com/i.png)',
          '![pr](//example.com/i.png)',
          '![abs](/api/x.png)',
          '![data](data:image/png;base64,AAAA)',
          '![up](../secret.png)',
        ].join(' ')}
        files={skill}
      />,
    );
    const imgs = [...container.querySelectorAll('img')].map((i) => [
      i.getAttribute('alt'),
      i.getAttribute('src'),
    ]);
    expect(imgs).toEqual([
      ['web', null],
      ['pr', null],
      ['abs', null],
      ['data', null],
      ['up', null],
    ]);
  });

  it('a relative image without files renders without src', () => {
    const { container } = renderWithApp(<Markdown source="![logo](img/a.png)" />);
    expect(container.querySelector('img')?.getAttribute('src')).toBeNull();
  });

  it('wraps the output in .prose with the given class', () => {
    const { container } = renderWithApp(<Markdown source="text" className="extra" />);
    expect(container.querySelector('.prose.extra')?.textContent).toBe('text');
  });
});
