import type { ArtifactView } from '@mcp/contracts';
import { screen } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { artifactKeys } from '@/api/artifacts.ts';
import { routes } from '@/app/routes.tsx';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
import {
  artifactPageHandlers,
  errorResponse,
  foldersHandler,
  server,
  signIn,
} from '../../test/msw/handlers.ts';
import { formatShortDate } from '@/lib/format.ts';
import { renderWithApp } from '../../test/setup.ts';
import { wholeText } from '../../test/wholeText.ts';

const SHA = 'a'.repeat(64);
const COMMIT = 'abcdef0123456789abcdef0123456789abcdef01';

/** Records every request under the artifact, then lets the specific handlers answer. */
function artifactHandlers(kind: string, slug: string, view: ArtifactView, seen: string[] = []) {
  server.use(
    ...artifactPageHandlers(),
    // Asked beside every version shown; `seen` is about the content requests.
    http.get(`/api/artifacts/${kind}/${slug}/checks`, () =>
      HttpResponse.json({ high: 0, warnings: 0, findings: [] }),
    ),
    http.get(`/api/artifacts/${kind}/${slug}/*`, ({ request }) => {
      seen.push(new URL(request.url).pathname + new URL(request.url).search);
      return errorResponse(500, 'unexpected');
    }),
    http.get(`/api/artifacts/${kind}/${slug}`, ({ request }) => {
      seen.push(new URL(request.url).pathname);
      return HttpResponse.json(view);
    }),
  );
  return seen;
}

const DAY = formatShortDate('2026-12-01T10:00:00Z');
/** What "About" (or the table of a subagent) says under a name. */
const fact = (name: string) => screen.getByText(name, { selector: 'dt' }).nextSibling?.textContent;

const skillEntry = (content: string) => ({ path: 'SKILL.md', content, sha256: SHA });

describe('ArtifactPage (skill)', () => {
  it('shows the header and SKILL.md without its front matter, with no file request', async () => {
    signIn();
    const seen = artifactHandlers(
      'skill',
      'deploy-docker',
      artifactView({ entry: skillEntry('---\nname: deploy-docker\n---\nBody text here\n') }),
    );
    renderWithApp(routes, { route: '/skills/deploy-docker' });
    expect(await screen.findByRole('heading', { level: 1, name: 'deploy-docker' })).toBeTruthy();
    expect(screen.getByText('Deploy with Docker')).toBeTruthy();
    expect(fact('Folder')).toBe('General');
    expect(fact('Version')).toBe(`1, ${DAY}`);
    expect(fact('Written by')).toBe('Anna');
    // Only of what has no version: the date of one is above.
    expect(screen.queryByText('Updated')).toBeNull();
    expect(await screen.findByText('Body text here')).toBeTruthy();
    expect(screen.queryByText(/name: deploy-docker/)).toBeNull();
    expect(seen).toEqual(['/api/artifacts/skill/deploy-docker']);
  });

  it('marks an archived skill', async () => {
    signIn();
    artifactHandlers('skill', 'deploy-docker', artifactView({ status: 'archived' }));
    renderWithApp(routes, { route: '/skills/deploy-docker' });
    expect(await screen.findByText('Archived', { selector: '[data-slot=badge]' })).toBeTruthy();
  });

  it('?version=1 reads that version and its files, and links back to the current one', async () => {
    signIn();
    const seen = artifactHandlers(
      'skill',
      'deploy-docker',
      artifactView({ version: 2, current: versionView({ number: 2 }) }),
    );
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/versions/1', ({ request }) => {
        seen.push(new URL(request.url).pathname);
        return HttpResponse.json(
          versionView({
            number: 1,
            name: 'old-name',
            description: 'Old description',
            files: [{ path: 'SKILL.md', size: 12, binary: false, sha256: SHA }],
          }),
        );
      }),
      http.get('/api/artifacts/skill/deploy-docker/file', ({ request }) => {
        const url = new URL(request.url);
        seen.push(`file ${url.searchParams.get('path')} v${url.searchParams.get('version')}`);
        return new HttpResponse('# Old body\n\n[ref](refs/a.md)\n', {
          headers: { 'content-type': 'text/plain' },
        });
      }),
    );
    renderWithApp(routes, { route: '/skills/deploy-docker?version=1' });
    expect(await screen.findByRole('heading', { level: 1, name: 'old-name' })).toBeTruthy();
    expect(screen.getByText('Old description')).toBeTruthy();
    expect(screen.getByText('This is version 1')).toBeTruthy();
    expect(fact('Version')).toBe(`1, ${DAY}`);
    expect(screen.getByRole('link', { name: 'To the current one' }).getAttribute('href')).toBe(
      '/skills/deploy-docker',
    );
    expect(await screen.findByRole('heading', { name: 'Old body' })).toBeTruthy();
    // A relative link stays on the old version.
    expect(screen.getByRole('link', { name: 'ref' }).getAttribute('href')).toBe(
      '/skills/deploy-docker?file=refs/a.md&version=1',
    );
    expect(seen).toContain('file SKILL.md v1');
    expect(seen).toContain('/api/artifacts/skill/deploy-docker/versions/1');
  });

  it.each([
    ['the current version', '', '/skills/deploy-docker?file=refs%2Fa.md'],
    ['an old version', '?version=1', '/skills/deploy-docker?file=refs%2Fa.md&version=1'],
  ])('a finding leads to its file in %s', async (_, search, href) => {
    signIn();
    artifactHandlers(
      'skill',
      'deploy-docker',
      artifactView({ version: 2, current: versionView({ number: 2 }) }),
    );
    const finding = { rule: 'r', severity: 'high', path: 'refs/a.md', line: 3, description: 'd' };
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/versions/1', () =>
        HttpResponse.json(versionView({ number: 1 })),
      ),
      http.get('/api/artifacts/skill/deploy-docker/file', () => new HttpResponse('text')),
      http.get('/api/artifacts/skill/deploy-docker/checks', () =>
        HttpResponse.json({ high: 1, warnings: 0, findings: [finding] }),
      ),
    );
    renderWithApp(routes, { route: `/skills/deploy-docker${search}` });
    const link = await screen.findByRole('link', { name: 'refs/a.md, line 3' });
    expect(link.getAttribute('href')).toBe(href);
  });

  it('a relative link on the current version does not pin it', async () => {
    signIn();
    artifactHandlers(
      'skill',
      'deploy-docker',
      artifactView({ entry: skillEntry('---\nname: deploy-docker\n---\n[ref](refs/a.md)\n') }),
    );
    renderWithApp(routes, { route: '/skills/deploy-docker' });
    expect((await screen.findByRole('link', { name: 'ref' })).getAttribute('href')).toBe(
      '/skills/deploy-docker?file=refs/a.md',
    );
  });

  it('?version= equal to the current version is the current page', async () => {
    signIn();
    const seen = artifactHandlers('skill', 'deploy-docker', artifactView());
    renderWithApp(routes, { route: '/skills/deploy-docker?version=1' });
    expect(await screen.findByRole('heading', { name: 'Deploy' })).toBeTruthy();
    expect(screen.queryByText(/This is version/)).toBeNull();
    expect(seen).toEqual(['/api/artifacts/skill/deploy-docker']);
  });

  it.each([
    [3, 'deploy-docker has versions 1 to 3.'],
    [1, 'deploy-docker has only version 1.'],
  ])('a version the server does not have names those it has (%i)', async (version, says) => {
    signIn();
    artifactHandlers(
      'skill',
      'deploy-docker',
      artifactView({ version, current: versionView({ number: version }) }),
    );
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/versions/9', () =>
        errorResponse(404, 'not_found', 'version not found'),
      ),
    );
    renderWithApp(routes, { route: '/skills/deploy-docker?version=9' });
    expect(await screen.findByText('No such version')).toBeTruthy();
    expect(screen.getByText(says)).toBeTruthy();
    expect(screen.getByRole('link', { name: 'To the current one' }).getAttribute('href')).toBe(
      '/skills/deploy-docker',
    );
  });

  it('an invalid ?version= shows "No such version" without any request', async () => {
    signIn();
    const seen = artifactHandlers('skill', 'deploy-docker', artifactView());
    renderWithApp(routes, { route: '/skills/deploy-docker?version=abc' });
    expect(await screen.findByText('No such version')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'To the current one' })).toBeTruthy();
    expect(seen).toEqual([]);
  });

  it('a version that did not load can be asked for again', async () => {
    signIn();
    artifactHandlers(
      'skill',
      'deploy-docker',
      artifactView({ version: 2, current: versionView({ number: 2 }) }),
    );
    const path = '/api/artifacts/skill/deploy-docker/versions/1';
    server.use(
      http.get(path, () => errorResponse(500, 'internal'), { once: true }),
      http.get(path, () => HttpResponse.json(versionView())),
      http.get('/api/artifacts/skill/deploy-docker/file', () => new HttpResponse('# Old body\n')),
    );
    const { user } = renderWithApp(routes, { route: '/skills/deploy-docker?version=1' });
    expect(await screen.findByText('The version could not be loaded')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('heading', { name: 'Old body' })).toBeTruthy();
  });

  it('a hidden or missing skill shows "Skill not found"', async () => {
    signIn();
    server.use(
      http.get('/api/artifacts/skill/ghost', () => errorResponse(404, 'not_found', 'not found')),
    );
    renderWithApp(routes, { route: '/skills/ghost' });
    expect(await screen.findByText('Skill not found')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Browse skills' }).getAttribute('href')).toBe(
      '/skills',
    );
  });

  it('another failure says so and can be tried again', async () => {
    signIn();
    artifactHandlers('skill', 'deploy-docker', artifactView());
    server.use(
      http.get(
        '/api/artifacts/skill/deploy-docker',
        () => new HttpResponse(null, { status: 500 }),
        {
          once: true,
        },
      ),
    );
    const { user } = renderWithApp(routes, { route: '/skills/deploy-docker' });
    expect(await screen.findByText('The skill could not be loaded')).toBeTruthy();
    expect(screen.getByText('Server error (500). Try again.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'deploy-docker' })).toBeTruthy();
  });

  it('a refresh that failed keeps what is shown', async () => {
    signIn();
    artifactHandlers('skill', 'deploy-docker', artifactView());
    const { queryClient } = renderWithApp(routes, { route: '/skills/deploy-docker' });
    await screen.findByRole('heading', { name: 'Deploy' });
    server.use(
      http.get('/api/artifacts/skill/deploy-docker', () => errorResponse(500, 'internal')),
    );
    void queryClient.invalidateQueries({ queryKey: artifactKeys.view('skill', 'deploy-docker') });
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Deploy' })).toBeTruthy();
  });

  it('while the first version waits says when the text comes, and asks for no file or version', async () => {
    signIn();
    const seen = artifactHandlers(
      'skill',
      'deploy-docker',
      artifactView({
        version: null,
        hasPending: true,
        current: null,
        entry: null,
        pending: versionView({ number: null, state: 'pending' }),
      }),
    );
    renderWithApp(routes, { route: '/skills/deploy-docker?version=1' });
    expect(await screen.findByText('Nothing is published yet')).toBeTruthy();
    expect(
      screen.getByText('The text appears here after a reviewer approves the first version.'),
    ).toBeTruthy();
    expect(screen.queryByText('Version', { selector: 'dt' })).toBeNull();
    expect(fact('Updated')).toBe(DAY);
    expect(screen.queryByRole('link', { name: 'History' })).toBeNull();
    expect(seen).toEqual(['/api/artifacts/skill/deploy-docker']);
  });

  it('does not say that nothing is published when a refresh has failed', async () => {
    signIn();
    const view = artifactView({ version: null, current: null, entry: null });
    artifactHandlers('skill', 'deploy-docker', view);
    const { queryClient } = renderWithApp(routes, { route: '/skills/deploy-docker' });
    expect(await screen.findByText('Nothing is published yet')).toBeTruthy();
    server.use(
      http.get('/api/artifacts/skill/deploy-docker', () => errorResponse(400, 'internal')),
    );
    await queryClient.invalidateQueries({ queryKey: artifactKeys.view('skill', 'deploy-docker') });
    expect(await screen.findByText('This page may be out of date')).toBeTruthy();
    expect(screen.queryByText('Nothing is published yet')).toBeNull();
    expect(screen.queryByText(/No version that you can see/)).toBeNull();
  });

  it.each([true, false])(
    'nothing published and nothing to see waits: canPublish %s',
    async (may) => {
      signIn();
      artifactHandlers(
        'skill',
        'deploy-docker',
        artifactView({ version: null, current: null, entry: null }),
      );
      server.use(foldersHandler([folderView({ canPublish: may })]));
      renderWithApp(routes, { route: '/skills/deploy-docker' });
      const says = 'No version that you can see waits for review.';
      expect(await screen.findByText(says)).toBeTruthy();
      // The rights have come.
      await screen.findByText('Go live at once');
      // Among the actions, and where the text would be.
      expect(screen.queryAllByRole('link', { name: 'Edit' })).toHaveLength(may ? 2 : 0);
    },
  );

  it('an imported skill shows its source and the short commit', async () => {
    signIn();
    artifactHandlers(
      'skill',
      'deploy-docker',
      artifactView({
        current: versionView({ sourceCommit: COMMIT }),
        source: {
          host: 'github.com',
          repo: 'acme/skills',
          path: 'docker/deploy',
          ref: null,
          syncedVersion: 1,
        },
      }),
    );
    renderWithApp(routes, { route: '/skills/deploy-docker' });
    await screen.findByText('Imported from');
    expect(fact('Imported from')).toBe('acme/skills/docker/deploycommit abcdef0');
  });

  it('an old version shows its own commit, not the current one', async () => {
    signIn();
    artifactHandlers(
      'skill',
      'deploy-docker',
      artifactView({
        version: 2,
        current: versionView({ number: 2, sourceCommit: COMMIT }),
        source: { host: 'github.com', repo: 'acme/skills', path: '', ref: null, syncedVersion: 2 },
      }),
    );
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/versions/1', () =>
        HttpResponse.json(
          versionView({
            number: 1,
            sourceCommit: '1234567' + '0'.repeat(33),
            files: [{ path: 'SKILL.md', size: 12, binary: false, sha256: SHA }],
          }),
        ),
      ),
      http.get(
        '/api/artifacts/skill/deploy-docker/file',
        () => new HttpResponse('# Old\n', { headers: { 'content-type': 'text/plain' } }),
      ),
    );
    renderWithApp(routes, { route: '/skills/deploy-docker?version=1' });
    await screen.findByText('Imported from');
    expect(fact('Imported from')).toBe('acme/skillscommit 1234567');
  });

  it('an import without a commit or a path shows only the repository', async () => {
    signIn();
    artifactHandlers(
      'skill',
      'deploy-docker',
      artifactView({
        source: { host: 'github.com', repo: 'acme/skills', path: '', ref: null, syncedVersion: 1 },
      }),
    );
    renderWithApp(routes, { route: '/skills/deploy-docker' });
    await screen.findByText('Imported from');
    expect(fact('Imported from')).toBe('acme/skills');
  });
});

const subagent = (fields: Record<string, unknown>, content: string) =>
  artifactView({
    kind: 'subagent',
    slug: 'reviewer',
    name: 'reviewer',
    description: 'Reviews code',
    current: versionView({
      name: 'reviewer',
      description: 'Reviews code',
      fields,
      files: [{ path: 'SUBAGENT.md', size: 40, binary: false, sha256: SHA }],
    }),
    entry: { path: 'SUBAGENT.md', content, sha256: SHA },
  });

describe('ArtifactPage (subagent)', () => {
  it('shows model, tools, skills as links and the prompt', async () => {
    signIn();
    const seen = artifactHandlers(
      'subagent',
      'reviewer',
      subagent(
        { tools: ['Read', 'Grep'], model: 'sonnet', skills: ['deploy-docker'] },
        '---\nname: reviewer\n---\nYou review code carefully.\n',
      ),
    );
    renderWithApp(routes, { route: '/subagents/reviewer' });
    expect(await screen.findByRole('heading', { level: 1, name: 'reviewer' })).toBeTruthy();
    expect(screen.getByText('Sonnet')).toBeTruthy();
    expect(fact('Tools')).toBe('Read, Grep');
    expect(screen.getByRole('link', { name: 'deploy-docker' }).getAttribute('href')).toBe(
      '/skills/deploy-docker',
    );
    expect(await screen.findByText('You review code carefully.')).toBeTruthy();
    expect(screen.queryByText(/name: reviewer/)).toBeNull();
    expect(screen.getByText(wholeText('skills-registry subagent install reviewer'))).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Copy the text' })).toBeTruthy();
    expect(seen).toEqual(['/api/artifacts/subagent/reviewer']);
  });

  it('an archived one has no command, for it cannot be installed', async () => {
    signIn();
    artifactHandlers('subagent', 'reviewer', { ...subagent({}, 'Prompt\n'), status: 'archived' });
    renderWithApp(routes, { route: '/subagents/reviewer' });
    expect(
      await screen.findByText('This subagent is archived: it cannot be installed.'),
    ).toBeTruthy();
    expect(screen.queryByText(/skills-registry subagent install/)).toBeNull();
  });

  it('one in an archived folder has no command either, and the page says why', async () => {
    signIn();
    artifactHandlers('subagent', 'reviewer', subagent({}, 'Prompt\n'));
    server.use(...artifactPageHandlers([folderView({ status: 'archived', canPublish: false })]));
    renderWithApp(routes, { route: '/subagents/reviewer' });
    expect(
      await screen.findByText('The folder General is archived: this subagent cannot be installed.'),
    ).toBeTruthy();
    expect(screen.queryByText(/skills-registry subagent install/)).toBeNull();
  });

  it('null tools read "All tools"', async () => {
    signIn();
    artifactHandlers(
      'subagent',
      'reviewer',
      subagent({ tools: null, model: 'inherit' }, 'Prompt\n'),
    );
    renderWithApp(routes, { route: '/subagents/reviewer' });
    expect(await screen.findByText('All tools')).toBeTruthy();
    expect(fact('Model')).toBe('Same as the main agent');
    expect(fact('Skills it loads')).toBe('No skills');
  });

  it('keeps relative links in the prompt inert', async () => {
    signIn();
    artifactHandlers('subagent', 'reviewer', subagent({}, 'See [the file](docs/x.md) now.\n'));
    renderWithApp(routes, { route: '/subagents/reviewer' });
    expect(await screen.findByText('the file')).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'the file' })).toBeNull();
  });

  it('an old version reads its prompt from the server with that version', async () => {
    signIn();
    const base = subagent({}, 'Current prompt\n');
    const seen = artifactHandlers('subagent', 'reviewer', {
      ...base,
      version: 2,
      current: base.current === null ? null : { ...base.current, number: 2 },
    });
    server.use(
      http.get('/api/artifacts/subagent/reviewer/versions/1', () =>
        HttpResponse.json(
          versionView({
            number: 1,
            name: 'reviewer',
            fields: { tools: ['Read'], model: 'opus', skills: [] },
            files: [{ path: 'SUBAGENT.md', size: 20, binary: false, sha256: SHA }],
          }),
        ),
      ),
      http.get('/api/artifacts/subagent/reviewer/file', ({ request }) => {
        const url = new URL(request.url);
        seen.push(`file ${url.searchParams.get('path')} v${url.searchParams.get('version')}`);
        return new HttpResponse('---\nname: reviewer\n---\nOld prompt\n', {
          headers: { 'content-type': 'text/plain' },
        });
      }),
    );
    renderWithApp(routes, { route: '/subagents/reviewer?version=1' });
    expect(await screen.findByText('Old prompt')).toBeTruthy();
    expect(screen.queryByText(/skills-registry subagent install/)).toBeNull();
    expect(screen.getByText('The current one is version 2.')).toBeTruthy();
    expect(screen.getByText('Opus')).toBeTruthy();
    expect(seen).toContain('file SUBAGENT.md v1');
  });

  it('a hidden or missing subagent shows "Subagent not found"', async () => {
    signIn();
    server.use(
      http.get('/api/artifacts/subagent/ghost', () => errorResponse(404, 'not_found', 'not found')),
    );
    renderWithApp(routes, { route: '/subagents/ghost' });
    expect(await screen.findByText('Subagent not found')).toBeTruthy();
  });
});
