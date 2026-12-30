import {
  FolderPolicy,
  type ArtifactSummary,
  type Baseline,
  type FolderView,
  type ReviewItem,
  type UserSummary,
} from '@mcp/contracts';
import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { routes } from '@/app/routes.tsx';
import { artifactSummary, folderView, reviewItem } from './fixtures.ts';
import { errorResponse, server, signIn } from './msw/handlers.ts';
import { renderWithApp } from './setup.ts';

export const ANNA = '11111111-1111-4111-8111-111111111111';
const person = (id: string, name: string): UserSummary => ({
  id,
  name,
  email: null,
  role: 'member',
  groups: [],
  disabled: false,
  createdAt: '2026-10-01T10:00:00Z',
  lastLoginAt: null,
  accessSuspendedAt: null,
  kind: 'person',
  sub: name.toLowerCase(),
});

export const some = (...groups: string[]) => ({ kind: 'groups' as const, groups });
export const everyone = { kind: 'all' as const };
export const openRules: FolderPolicy = {
  visibility: everyone,
  publishers: everyone,
  review: 'none',
};
export const closedRules: FolderPolicy = {
  visibility: some('eng'),
  publishers: some('eng'),
  review: 'required',
  reviewers: some('qa'),
};

const OPS = { slug: 'ops', name: 'Ops' };
export const ops = (policy?: FolderPolicy, rest: Partial<FolderView> = {}): FolderView =>
  folderView({
    ...OPS,
    description: 'Operations skills',
    counts: { skill: { active: 3, archived: 2 }, subagent: { active: 1, archived: 0 } },
    policy: policy ?? openRules,
    ownPolicy: policy !== undefined,
    review: policy?.review ?? 'none',
    ...rest,
  });

export const skillIn = (slug: string, rest: Partial<ArtifactSummary> = {}) =>
  artifactSummary({ slug, name: slug, folder: OPS, ...rest });
export const givenIn = (skill: string, folder = OPS.slug): Baseline => ({
  skill,
  folder,
  access: everyone,
  mode: 'default',
});
export const waitingIn = (slug: string, folder = OPS): ReviewItem =>
  reviewItem({ artifact: skillIn(slug, { folder, hasPending: true }) });

/** What the server has; a test changes it as somebody else would. */
export interface World {
  folder: FolderView;
  users: UserSummary[] | null;
  baselines: Baseline[] | null;
  reviews: ReviewItem[] | null;
  skills: ArtifactSummary[] | null;
  /** The folders are not answered. */
  foldersFail: boolean;
  /** Changes of the rules that came: a body, or null for a removal. */
  sent: unknown[];
  /** The query of each of them. */
  asked: string[];
  refuse: Response | undefined;
}

/** What a folder that was changed since is answered with. */
export const stale = () =>
  errorResponse(409, 'version_conflict', 'folder "ops" was changed meanwhile; reload it');

const listed = (rows: object[] | null) =>
  rows ? HttpResponse.json(rows) : errorResponse(500, 'internal');

/** An administrator, the folder Ops, and what its page asks for. `null` is not answered. */
export function folderWorld(folder: FolderView, more: Partial<World> = {}): World {
  const world: World = {
    folder,
    users: [person(ANNA, 'Anna Ivanova')],
    baselines: [],
    reviews: [],
    skills: [],
    foldersFail: false,
    sent: [],
    asked: [],
    refuse: undefined,
    ...more,
  };
  signIn('admin');
  const change = (request: Request, body: unknown, next: FolderView) => {
    world.sent.push(body);
    world.asked.push(new URL(request.url).search);
    if (world.refuse) return world.refuse;
    world.folder = next;
    return HttpResponse.json(next);
  };
  server.use(
    http.get('/api/folders', () => listed(world.foldersFail ? null : [folderView(), world.folder])),
    http.get('/api/groups/known', () => HttpResponse.json(['eng', 'qa'])),
    http.get('/api/users', () => listed(world.users)),
    http.get('/api/baselines', () => listed(world.baselines)),
    http.get('/api/reviews', () => listed(world.reviews)),
    http.get('/api/artifacts/skill', () =>
      world.skills
        ? HttpResponse.json({ artifacts: world.skills })
        : errorResponse(500, 'internal'),
    ),
    http.put('/api/folders/ops/policy', async ({ request }) => {
      const body = FolderPolicy.parse(await request.json());
      return change(request, body, {
        ...world.folder,
        policy: body,
        ownPolicy: true,
        review: body.review,
      });
    }),
    http.delete('/api/folders/ops/policy', ({ request }) =>
      change(request, null, {
        ...world.folder,
        policy: openRules,
        ownPolicy: false,
        review: 'none',
      }),
    ),
  );
  return world;
}

/** From now on the folders are answered only after the returned function was called. */
export function holdFolders(world: World): () => void {
  let go!: () => void;
  const wait = new Promise<void>((resolve) => {
    go = resolve;
  });
  server.use(
    http.get('/api/folders', async () => {
      await wait;
      return HttpResponse.json([folderView(), world.folder]);
    }),
  );
  return go;
}

export async function openFolder() {
  const app = renderWithApp(routes, { route: '/admin/folders/ops' });
  await screen.findByRole('heading', { name: /^Ops/, level: 1 });
  return app;
}

export const region = (name: string) => within(screen.getByRole('region', { name }));

/** Nothing reaches a button that is off, also when it keeps its focus. */
export const isOff = (button: HTMLElement) =>
  button.hasAttribute('disabled') || button.getAttribute('aria-disabled') === 'true';
