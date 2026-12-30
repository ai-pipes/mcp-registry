import type { ArtifactView, FolderView } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { artifactView, folderView, versionView } from '../../test/fixtures.ts';
import { moveTargets } from './moveTargets.ts';

const member = { userId: 'me', isAdmin: false };
const by = (authorId: string) => artifactView({ current: versionView({ authorId }) });
const folder = (slug: string, more: Partial<FolderView> = {}) =>
  folderView({ slug, name: slug, ...more });
const reviewed = (slug: string, canReview: boolean) =>
  folder(slug, { review: 'required', canReview });

function targets(artifact: ArtifactView, folders: FolderView[], me = member) {
  const { offered, notOffered } = moveTargets(artifact, [folderView(), ...folders], me);
  return {
    offered: offered.map((f) => f.slug),
    notOffered: notOffered.map(({ folder: f, why }) => [f.slug, why]),
  };
}

describe('moveTargets', () => {
  it('offers the other active folders one may publish into, by name', () => {
    expect(
      targets(by('other'), [
        folder('docs'),
        folder('archive', { status: 'archived' }),
        folder('closed', { canPublish: false }),
        folder('apps'),
      ]),
    ).toEqual({ offered: ['apps', 'docs'], notOffered: [] });
  });

  it('says of a folder with a review why it is not offered', () => {
    const folders = [reviewed('ours', true), reviewed('legal', false)];
    expect(targets(by('other'), folders)).toEqual({
      offered: ['ours'],
      notOffered: [['legal', 'notReviewer']],
    });
    expect(targets(by('me'), folders)).toEqual({
      offered: [],
      notOffered: [
        ['legal', 'notReviewer'],
        ['ours', 'ownVersion'],
      ],
    });
  });

  it('says nothing of a folder one may not publish into', () => {
    const closed = folder('legal', { review: 'required', canPublish: false });
    expect(targets(by('other'), [closed])).toEqual({ offered: [], notOffered: [] });
  });

  it('nothing published is nobody’s own version', () => {
    const draft = artifactView({
      version: null,
      current: null,
      pending: versionView({ authorId: 'me', number: null, state: 'pending' }),
    });
    expect(targets(draft, [reviewed('ours', true), reviewed('legal', false)])).toEqual({
      offered: ['ours'],
      notOffered: [['legal', 'notReviewer']],
    });
  });

  it('offers an administrator all of them', () => {
    expect(
      targets(by('me'), [reviewed('ours', true), folder('docs')], { ...member, isAdmin: true }),
    ).toEqual({ offered: ['docs', 'ours'], notOffered: [] });
  });
});
