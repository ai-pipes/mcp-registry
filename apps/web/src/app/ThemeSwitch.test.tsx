import { screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vite-plus/test';
import { setThemeChoice, THEME_KEY } from '@/lib/theme.ts';
import { renderWithApp } from '../../test/setup.ts';
import { ThemeSwitch } from './ThemeSwitch.tsx';

afterEach(() => {
  setThemeChoice('system');
  document.documentElement.classList.remove('dark');
});

describe('ThemeSwitch', () => {
  it('offers System, Light and Dark, and applies and stores the choice', async () => {
    const { user } = renderWithApp(<ThemeSwitch />);
    const trigger = screen.getByRole('combobox', { name: 'Theme' });
    const shown = () => trigger.querySelector('[data-slot="select-value"]')?.textContent;
    expect(shown()).toBe('System');

    await user.click(trigger);
    const options = await screen.findAllByRole('option');
    expect(options.map((o) => o.textContent)).toEqual(['System', 'Light', 'Dark']);

    await user.click(screen.getByRole('option', { name: 'Dark' }));
    await waitFor(() => expect(shown()).toBe('Dark'));
    expect(document.documentElement.classList.contains('dark')).toBe(true);
    expect(localStorage.getItem(THEME_KEY)).toBe('dark');
  });
});
