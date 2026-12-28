import type { ArtifactView, SkillSetChoices } from '@mcp/contracts';
import { act, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { z } from 'zod';
import { describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { artifactView, versionView } from '../../test/fixtures.ts';
import { artifactPageHandlers, errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { SKILL_SET_CHANGE } from '@/skillset/useMySkill.ts';

function setup(view: ArtifactView, route: string, choices?: SkillSetChoices) {
  const seen: { path: string; body: unknown }[] = [];
  let current = choices ?? { skills: [], folders: [], hidden: [] };
  server.use(
    http.get('/api/skill-set', () => HttpResponse.json([])),
    http.get('/api/skill-set/choices', () => HttpResponse.json(current)),
    ...artifactPageHandlers(),
    http.get('/api/artifacts/:kind/:slug', () => HttpResponse.json(view)),
    http.post('/api/skill-set/:action', async ({ request, params }) => {
      const body = z.object({ skill: z.string() }).parse(await request.json());
      seen.push({ path: String(params.action), body });
      current = {
        ...current,
        skills: params.action === 'subscribe' ? [body.skill] : [],
      };
      return new HttpResponse(null, { status: 204 });
    }),
  );
  const { queryClient } = renderWithApp(routes, { route });
  return { seen, queryClient };
}

describe('SubscribeButton', () => {
  it('subscribe posts {skill} and the button flips to Remove', async () => {
    signIn();
    const user = userEvent.setup();
    const { seen } = setup(artifactView(), '/skills/deploy-docker');
    await user.click(await screen.findByRole('button', { name: 'Add to my skills' }));
    expect(await screen.findByRole('button', { name: 'Remove from my skills' })).toBeTruthy();
    expect(await screen.findByText('Added to your skills')).toBeTruthy();
    expect(seen).toEqual([{ path: 'subscribe', body: { skill: 'deploy-docker' } }]);
  });

  it('unsubscribe posts {skill} and flips back', async () => {
    signIn();
    const user = userEvent.setup();
    const { seen } = setup(artifactView(), '/skills/deploy-docker', {
      skills: ['deploy-docker'],
      folders: [],
      hidden: [],
    });
    await user.click(await screen.findByRole('button', { name: 'Remove from my skills' }));
    expect(await screen.findByRole('button', { name: 'Add to my skills' })).toBeTruthy();
    expect(seen).toEqual([{ path: 'unsubscribe', body: { skill: 'deploy-docker' } }]);
  });

  it.each([
    [[], 'Add to my skills', 'Remove from my skills', 'Added to your skills'],
    [['deploy-docker'], 'Remove from my skills', 'Add to my skills', 'Removed from your skills'],
  ])(
    'shows what was done when the choices cannot be read afterwards: %j',
    async (skills, before, after, told) => {
      signIn();
      const user = userEvent.setup();
      setup(artifactView(), '/skills/deploy-docker', { skills, folders: [], hidden: [] });
      const button = await screen.findByRole('button', { name: before });
      server.use(http.get('/api/skill-set/choices', () => errorResponse(500, 'internal')));
      await user.click(button);
      expect(await screen.findByText(told)).toBeTruthy();
      expect(await screen.findByRole('button', { name: after })).toBeTruthy();
    },
  );

  it('waits while something else changes the set', async () => {
    signIn();
    const user = userEvent.setup();
    const { seen, queryClient } = setup(artifactView(), '/skills/deploy-docker');
    const button = await screen.findByRole<HTMLButtonElement>('button', {
      name: 'Add to my skills',
    });
    let finish!: () => void;
    const other = new Promise<void>((resolve) => {
      finish = resolve;
    });
    let running!: Promise<unknown>;
    act(() => {
      running = queryClient
        .getMutationCache()
        .build(queryClient, { mutationKey: SKILL_SET_CHANGE, mutationFn: () => other })
        .execute(undefined);
    });
    await waitFor(() => expect(button.disabled).toBe(true));
    finish();
    await running;
    await waitFor(() => expect(button.disabled).toBe(false));
    await user.click(button);
    expect(await screen.findByText('Added to your skills')).toBeTruthy();
    expect(seen).toHaveLength(1);
  });

  it('is not offered for a subagent', async () => {
    signIn();
    setup(artifactView({ kind: 'subagent', slug: 'reviewer' }), '/subagents/reviewer');
    await screen.findByRole('heading', { level: 1, name: 'deploy-docker' });
    expect(screen.queryByRole('button', { name: /my skills/ })).toBeNull();
  });

  it('is not offered for an archived skill or one with nothing published', async () => {
    signIn();
    setup(artifactView({ status: 'archived' }), '/skills/deploy-docker');
    await screen.findByText('Archived', { selector: '[data-slot=badge]' });
    expect(screen.queryByRole('button', { name: 'Add to my skills' })).toBeNull();
  });

  it('is not offered when nothing is published', async () => {
    signIn();
    setup(
      artifactView({
        version: null,
        current: null,
        entry: null,
        pending: versionView({ number: null, state: 'pending' }),
        hasPending: true,
      }),
      '/skills/deploy-docker',
    );
    await screen.findByText('Not published yet');
    expect(screen.queryByRole('button', { name: 'Add to my skills' })).toBeNull();
  });

  it('an archived skill already subscribed can still be removed', async () => {
    signIn();
    setup(artifactView({ status: 'archived' }), '/skills/deploy-docker', {
      skills: ['deploy-docker'],
      folders: [],
      hidden: [],
    });
    expect(await screen.findByRole('button', { name: 'Remove from my skills' })).toBeTruthy();
  });
});
