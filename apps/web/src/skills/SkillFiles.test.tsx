import type { ManifestFile } from '@mcp/contracts';
import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { fileUrl } from '@/api/artifacts.ts';
import { server } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { SkillFiles } from './SkillFiles.tsx';

const SHA = 'a'.repeat(64);
const file = (path: string, over: Partial<ManifestFile> = {}): ManifestFile => ({
  path,
  size: 10,
  binary: false,
  sha256: SHA,
  ...over,
});
const entry = {
  path: 'SKILL.md',
  content: '---\nname: deploy-docker\n---\n# Deploy\n',
  sha256: SHA,
};

interface Seen {
  url: URL;
}

/** Answers every file read with `text` and records the URLs. */
function filesHandler(text: string, seen: Seen[] = []) {
  return http.get('/api/artifacts/skill/deploy-docker/file', ({ request }) => {
    seen.push({ url: new URL(request.url) });
    return new HttpResponse(text, { headers: { 'content-type': 'text/plain' } });
  });
}

function renderFiles(
  files: ManifestFile[],
  route = '/skills/deploy-docker',
  props: { entry?: typeof entry | null; version?: number; old?: boolean } = {},
) {
  return renderWithApp(
    <SkillFiles
      kind="skill"
      slug="deploy-docker"
      version={props.version ?? 1}
      files={files}
      entry={props.entry === undefined ? entry : props.entry}
      old={props.old ?? false}
    />,
    { route },
  );
}

describe('SkillFiles', () => {
  it('lists SKILL.md first, then the files by path, and marks the selected one', () => {
    renderFiles([file('z.txt'), file('SKILL.md'), file('docs/b.md'), file('a.txt')]);
    const links = within(screen.getByRole('navigation', { name: 'Files' })).getAllByRole('link');
    expect(links.map((l) => l.textContent)).toEqual(['SKILL.md', 'a.txt', 'docs/b.md', 'z.txt']);
    expect(links[0]?.getAttribute('aria-current')).toBe('true');
    expect(links[1]?.getAttribute('aria-current')).toBeNull();
  });

  it('shows the entry SKILL.md without its front matter and without a request', async () => {
    const seen: Seen[] = [];
    server.use(filesHandler('never', seen));
    renderFiles([file('SKILL.md')]);
    expect(await screen.findByRole('heading', { name: 'Deploy' })).toBeTruthy();
    expect(screen.queryByText(/name: deploy-docker/)).toBeNull();
    expect(seen).toEqual([]);
  });

  it('reads SKILL.md of an old version from the server with that version', async () => {
    const seen: Seen[] = [];
    server.use(filesHandler('# Old text\n', seen));
    renderFiles([file('SKILL.md')], '/skills/deploy-docker?version=1', { entry: null });
    expect(await screen.findByRole('heading', { name: 'Old text' })).toBeTruthy();
    expect(seen.map((s) => s.url.searchParams.get('version'))).toEqual(['1']);
    expect(seen[0]?.url.searchParams.get('path')).toBe('SKILL.md');
  });

  it('?file= with reserved characters fetches that path and shows it as text', async () => {
    const path = 'notes/a b#?%&+ü.txt';
    const seen: Seen[] = [];
    server.use(filesHandler('plain <b>text</b>', seen));
    const { container } = renderFiles(
      [file('SKILL.md'), file(path)],
      `/skills/deploy-docker?file=${encodeURIComponent(path)}`,
    );
    const text = await screen.findByText('plain <b>text</b>');
    expect(text.closest('pre')).toBeTruthy();
    expect(container.querySelector('pre b')).toBeNull();
    expect(seen).toHaveLength(1);
    expect(seen[0]?.url.searchParams.get('path')).toBe(path);
    expect(seen[0]?.url.searchParams.get('version')).toBe('1');
  });

  it('a tree link selects its file and keeps the other query parameters', async () => {
    server.use(filesHandler('echo hi'));
    const { user, router } = renderFiles(
      [file('SKILL.md'), file('scripts/run.sh')],
      '/skills/deploy-docker?version=1&x=y',
    );
    await user.click(screen.getByRole('link', { name: 'scripts/run.sh' }));
    expect(await screen.findByText('echo hi')).toBeTruthy();
    const params = new URLSearchParams(router.state.location.search);
    expect(params.get('file')).toBe('scripts/run.sh');
    expect(params.get('version')).toBe('1');
    expect(params.get('x')).toBe('y');
  });

  it('a relative link in SKILL.md opens that file in the page', async () => {
    server.use(filesHandler('echo hi'));
    const { user, router } = renderFiles([file('SKILL.md'), file('scripts/run.sh')], undefined, {
      entry: { ...entry, content: '# Deploy\n\n[run it](scripts/run.sh)\n' },
    });
    await user.click(await screen.findByRole('link', { name: 'run it' }));
    expect(await screen.findByText('echo hi')).toBeTruthy();
    expect(new URLSearchParams(router.state.location.search).get('file')).toBe('scripts/run.sh');
  });

  it('shows a binary file as a download link to the versioned file URL', () => {
    const seen: Seen[] = [];
    server.use(filesHandler('never', seen));
    renderFiles(
      [file('SKILL.md'), file('img/logo 1.png', { binary: true })],
      `/skills/deploy-docker?file=${encodeURIComponent('img/logo 1.png')}`,
    );
    expect(screen.getByText('This file is binary and cannot be shown.')).toBeTruthy();
    const link = screen.getByRole('link', { name: 'Download' });
    expect(link.getAttribute('href')).toBe(fileUrl('skill', 'deploy-docker', 'img/logo 1.png', 1));
    expect(link.hasAttribute('download')).toBe(true);
    expect(seen).toEqual([]);
  });

  it('says an empty file is empty without a request', () => {
    const seen: Seen[] = [];
    server.use(filesHandler('never', seen));
    renderFiles(
      [file('SKILL.md'), file('empty.txt', { size: 0 })],
      '/skills/deploy-docker?file=empty.txt',
    );
    expect(screen.getByText('This file is empty.')).toBeTruthy();
    expect(seen).toEqual([]);
  });

  it('a ?file= that is not in the manifest says so and requests nothing', () => {
    const seen: Seen[] = [];
    server.use(filesHandler('never', seen));
    renderFiles([file('SKILL.md')], '/skills/deploy-docker?file=nope.txt');
    expect(screen.getByText('This version has no such file.')).toBeTruthy();
    expect(seen).toEqual([]);
  });

  it('shows markdown files other than SKILL.md rendered, without front matter', async () => {
    server.use(filesHandler('---\na: 1\n---\n## Notes heading\n'));
    renderFiles([file('SKILL.md'), file('docs/n.md')], '/skills/deploy-docker?file=docs%2Fn.md');
    expect(await screen.findByRole('heading', { name: 'Notes heading' })).toBeTruthy();
  });

  it('a relative link in a nested Markdown file opens its sibling, unpinned on the current version', async () => {
    server.use(filesHandler('[next](b.md)\n'));
    renderFiles([file('SKILL.md'), file('docs/n.md')], '/skills/deploy-docker?file=docs%2Fn.md');
    expect((await screen.findByRole('link', { name: 'next' })).getAttribute('href')).toBe(
      '/skills/deploy-docker?file=docs/b.md',
    );
  });

  it('on an old version a relative link keeps the version', async () => {
    server.use(filesHandler('[next](b.md)\n'));
    renderFiles(
      [file('SKILL.md'), file('docs/n.md')],
      '/skills/deploy-docker?version=1&file=docs%2Fn.md',
      { entry: null, old: true },
    );
    expect((await screen.findByRole('link', { name: 'next' })).getAttribute('href')).toBe(
      '/skills/deploy-docker?file=docs/b.md&version=1',
    );
  });

  it('shows a failed read as an error', async () => {
    server.use(
      http.get(
        '/api/artifacts/skill/deploy-docker/file',
        () => new HttpResponse(null, { status: 500 }),
      ),
    );
    renderFiles([file('SKILL.md'), file('a.txt')], '/skills/deploy-docker?file=a.txt');
    expect(await screen.findByText('Server error (500). Try again.')).toBeTruthy();
  });
});
