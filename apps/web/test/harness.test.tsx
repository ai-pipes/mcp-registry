import {
  ArtifactSummary,
  ArtifactView,
  Baseline,
  FolderView,
  ReviewItem,
  SkillSetEntry,
  VersionView,
} from '@mcp/contracts';
import { screen } from '@testing-library/react';
import { useParams } from 'react-router';
import { describe, expect, it } from 'vite-plus/test';
import {
  artifactSummary,
  artifactView,
  baseline,
  folderView,
  reviewItem,
  skillSetEntry,
  versionView,
} from './fixtures.ts';
import { foldersHandler, server, signIn } from './msw/handlers.ts';
import { renderWithApp } from './setup.ts';

function SlugProbe() {
  const { slug } = useParams();
  return <p>slug={slug ?? 'none'}</p>;
}

describe('the clock', () => {
  it('starts on the day the fixtures are written for, whatever the day of the run, and goes on', async () => {
    const start = Date.now();
    expect(new Date().getFullYear()).toBe(2026);
    await expect.poll(() => Date.now()).toBeGreaterThan(start);
    expect(new Date('2030-05-06T07:08:09Z').toISOString()).toBe('2030-05-06T07:08:09.000Z');
    expect(new Date()).toBeInstanceOf(Date);
  });
});

describe('renderWithApp', () => {
  it('mounts an element at `path`, so it receives route params', () => {
    renderWithApp(<SlugProbe />, { route: '/servers/gitea', path: '/servers/:slug' });
    expect(screen.getByText('slug=gitea')).toBeTruthy();
  });

  it('mounts an element at every path by default', () => {
    renderWithApp(<SlugProbe />, { route: '/anything/here' });
    expect(screen.getByText('slug=none')).toBeTruthy();
  });
});

describe('artifact fixtures', () => {
  it('satisfy the contracts', () => {
    expect(VersionView.parse(versionView())).toBeTruthy();
    expect(ArtifactSummary.parse(artifactSummary())).toBeTruthy();
    expect(ArtifactView.parse(artifactView())).toBeTruthy();
    expect(FolderView.parse(folderView())).toBeTruthy();
    expect(ReviewItem.parse(reviewItem())).toBeTruthy();
    expect(SkillSetEntry.parse(skillSetEntry())).toBeTruthy();
    expect(Baseline.parse(baseline())).toBeTruthy();
  });

  it('overrides win', () => {
    expect(artifactView({ slug: 'other' }).slug).toBe('other');
    expect(versionView({ number: null, state: 'pending' }).number).toBeNull();
  });
});

describe('artifact handlers', () => {
  it('signIn stubs /api/auth/me and foldersHandler answers any status', async () => {
    signIn('admin', 'u9');
    server.use(foldersHandler());
    const me = await (await fetch('/api/auth/me')).json();
    expect(me).toMatchObject({ userId: 'u9', role: 'admin' });
    const folders = await (await fetch('/api/folders?status=all')).json();
    expect(FolderView.array().parse(folders)).toHaveLength(1);
  });
});
