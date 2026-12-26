import { screen } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';

/** Opens the panel under the name of the person `signIn` signs in; "Sign out" and the theme are there. */
export async function openAccount(user: UserEvent): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'Anna, account' }));
  return screen.findByRole('dialog', { name: 'Anna' });
}
