import type { ManifestFile } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { fileUrl } from '@/api/artifacts.ts';
import { strings } from '@/strings.ts';
import { withoutClipboard } from '../../test/clipboard.ts';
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

const COPY = { name: 'Copy the text' };

describe('SkillFiles', () => {
  // The clipboard outlives a test, and what is put in the place of its methods with it.
  afterEach(() => vi.restoreAllMocks());

  it('lists SKILL.md first, then the files by path, and marks the selected one', () => {
    renderFiles([file('z.txt'), file('SKILL.md'), file('docs/b.md'), file('a.txt')]);
    const links = within(screen.getByRole('navigation', { name: 'Files' })).getAllByRole('link');
    expect(links.map((l) => l.textContent)).toEqual(['SKILL.md', 'a.txt', 'docs/b.md', 'z.txt']);
    expect(links[0]?.getAttribute('aria-current')).toBe('true');
    expect(links[1]?.getAttribute('aria-current')).toBeNull();
    expect(screen.getByText('4 files')).toBeTruthy();
  });

  it('has no list of files for one file, unless another one was asked for', async () => {
    const { unmount } = renderFiles([file('SKILL.md')]);
    await screen.findByRole('heading', { name: 'Deploy' });
    expect(screen.queryByRole('navigation', { name: 'Files' })).toBeNull();
    unmount();
    // The way out of an address that leads nowhere.
    renderFiles([file('SKILL.md')], '/skills/deploy-docker?file=nope.txt');
    expect(screen.getByRole('link', { name: 'SKILL.md' })).toBeTruthy();
  });

  it('copies the source, with the front matter and the marks that the page does not show', async () => {
    const { user } = renderFiles([file('SKILL.md')]);
    await user.click(await screen.findByRole('button', COPY));
    expect(await navigator.clipboard.readText()).toBe(entry.content);
    expect(await screen.findByText('Copied')).toBeTruthy();
    expect(screen.queryByRole('textbox')).toBeNull();
  });

  it('without a clipboard opens the source, selected, until another file is open', async () => {
    server.use(filesHandler('echo hi'));
    const { user } = renderFiles([file('SKILL.md'), file('run.sh')]);
    const copy = await screen.findByRole('button', COPY);
    withoutClipboard();
    await user.click(copy);
    const field = await screen.findByRole<HTMLTextAreaElement>('textbox', {
      description: strings.copy.failed,
    });
    const selected = () => field.value.slice(field.selectionStart, field.selectionEnd);
    expect(field.value).toBe(entry.content);
    expect(field.readOnly).toBe(true);
    expect(document.activeElement).toBe(field);
    expect(selected()).toBe(entry.content);

    // Again, after the selection was lost.
    field.setSelectionRange(0, 0);
    await user.click(copy);
    await waitFor(() => expect(selected()).toBe(entry.content));

    await user.click(screen.getByRole('link', { name: 'run.sh' }));
    await screen.findByText('echo hi');
    expect(screen.queryByRole('textbox')).toBeNull();
  });

  it.each([
    [file('SKILL.md'), 'SKILL.md'],
    [file('scripts/run.sh'), 'run.sh'],
    [file('img/logo.png', { binary: true }), 'logo.png'],
    [file('empty.txt', { size: 0 }), 'empty.txt'],
  ])('$path can be downloaded in the version that is shown', async (shown, name) => {
    server.use(filesHandler('echo hi'));
    const { queryClient } = renderFiles(
      [file('other.md'), shown],
      `/skills/deploy-docker?file=${encodeURIComponent(shown.path)}`,
      { version: 4 },
    );
    const link = screen.getByRole('link', { name: 'Download' });
    expect(link.getAttribute('href')).toBe(fileUrl('skill', 'deploy-docker', shown.path, 4));
    expect(link.getAttribute('href')).toContain('version=4');
    expect(link.getAttribute('download')).toBe(name);
    // Or the next test would get the request.
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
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
    expect(link.getAttribute('download')).toBe('logo 1.png');
    expect(screen.queryByRole('button', COPY)).toBeNull();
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
    expect(screen.queryByRole('button', COPY)).toBeNull();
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

  it('shows a failed read as an error, and reads again', async () => {
    server.use(
      http.get(
        '/api/artifacts/skill/deploy-docker/file',
        () => new HttpResponse(null, { status: 500 }),
      ),
    );
    const { user } = renderFiles(
      [file('SKILL.md'), file('a.txt')],
      '/skills/deploy-docker?file=a.txt',
    );
    expect(await screen.findByText('Server error (500). Try again.')).toBeTruthy();
    expect(screen.getByText('The file could not be loaded')).toBeTruthy();
    expect(screen.queryByRole('button', COPY)).toBeNull();
    server.use(filesHandler('at last'));
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('at last')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    // The button is gone, and the focus went to the file.
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'a.txt' }));
  });
});
