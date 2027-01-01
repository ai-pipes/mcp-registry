import { screen } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { useState } from 'react';
import { describe, expect, it } from 'vite-plus/test';
import { server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { GroupsInput } from './GroupsInput.tsx';

function Field() {
  const [groups, setGroups] = useState<string[]>([]);
  const [draft, setDraft] = useState('');
  return (
    <>
      <label htmlFor="groups">Groups</label>
      <GroupsInput
        id="groups"
        value={groups}
        onChange={setGroups}
        draft={draft}
        onDraftChange={setDraft}
      />
      <button type="button">Elsewhere</button>
    </>
  );
}

async function open() {
  server.use(
    http.get('/api/groups/known', () => HttpResponse.json(['dev', 'developers', 'devops'])),
  );
  const { user } = renderWithApp([{ path: '/', element: <Field /> }], { route: '/' });
  const input = await screen.findByRole<HTMLInputElement>('combobox', { name: 'Groups' });
  await user.click(input);
  await screen.findByRole('option', { name: 'devops' });
  return { user, input };
}
const picked = () =>
  screen
    .queryAllByRole('button', { name: /^Remove group / })
    .map((button) => button.getAttribute('aria-label')?.replace('Remove group ', ''));

describe('a group that is suggested for what was typed', () => {
  it('is added alone with the arrows and Enter, not the typed text', async () => {
    const { user, input } = await open();
    await user.type(input, 'deve');
    await user.keyboard('{ArrowDown}{Enter}');
    expect(picked()).toEqual(['developers']);
    expect(input.value).toBe('');
  });

  it('is added alone with a click', async () => {
    const { user, input } = await open();
    await user.type(input, 'deve');
    await user.click(await screen.findByRole('option', { name: 'developers' }));
    expect(picked()).toEqual(['developers']);
    expect(input.value).toBe('');
  });
});

describe('what was typed as a group', () => {
  it('is added with Enter while nothing is highlighted', async () => {
    const { user, input } = await open();
    await user.type(input, 'deve{Enter}');
    expect(picked()).toEqual(['deve']);
  });

  it('is kept when the list closes by itself', async () => {
    const { user, input } = await open();
    await user.type(input, 'deve');
    // The open list hides the rest of the page from who cannot see it.
    await user.click(screen.getByText('Elsewhere'));
    expect(picked()).toEqual(['deve']);
    expect(input.value).toBe('');
  });
});
