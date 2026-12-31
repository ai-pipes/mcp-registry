import type { FolderView } from '@mcp/contracts';
import { screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vite-plus/test';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { folderView } from '../../test/fixtures.ts';
import { signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { PublishPanel, type PublishPanelProps } from './PublishPanel.tsx';

const review = folderView({ review: 'required' });

function show(
  rules: FolderView | undefined,
  over: Partial<PublishPanelProps> = {},
  role: 'admin' | 'member' = 'member',
) {
  const onSave = vi.fn();
  signIn(role);
  const app = renderWithApp(
    <AuthProvider>
      <PublishPanel
        kind="skill"
        slug="demo"
        folder={null}
        rules={rules}
        message=""
        onMessageChange={() => {}}
        formError={null}
        saving={false}
        onSave={onSave}
        {...over}
      />
    </AuthProvider>,
  );
  return { ...app, onSave };
}

describe('PublishPanel', () => {
  it.each([
    ['published at once', folderView(), 'Publish', 'Publishing…'],
    ['reviewed', review, 'Send for review', 'Sending…'],
    ['not known', undefined, 'Save', 'Saving…'],
  ])('names what it does where changes are %s', async (_, rules, button, running) => {
    const first = show(rules);
    await first.user.click(await screen.findByRole('button', { name: button }));
    expect(first.onSave).toHaveBeenCalledOnce();
    first.unmount();
    const second = show(rules, { saving: true });
    await second.user.click(await screen.findByRole('button', { name: running }));
    expect(second.onSave).not.toHaveBeenCalled();
  });

  it('promises nothing the server does not tell', async () => {
    show(undefined);
    await screen.findByRole('button', { name: 'Save' });
    expect(screen.queryByRole('list')).toBeNull();
    expect(screen.queryByText(/the reviewer reads it/)).toBeNull();
  });

  it('says nothing of who sees it when that is not told', async () => {
    show(review);
    await screen.findByText('A reviewer approves it first.');
    expect(screen.queryByText(/will see it/)).toBeNull();
    expect(screen.getByText(/and the reviewer reads it/)).toBeTruthy();
  });

  it('tells hidden characters of a refusal', async () => {
    show(review, { formError: 'bad \u202Ename' });
    expect((await screen.findByRole('alert')).textContent).toContain('U+202E');
  });

  it('tells an administrator that the review holds for them too', async () => {
    show(review, {}, 'admin');
    expect(
      await screen.findByText('A reviewer approves it first. That holds for administrators too.'),
    ).toBeTruthy();
  });
});
