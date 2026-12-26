import { screen, within } from '@testing-library/react';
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
    const group = screen.getByRole('radiogroup', { name: 'Theme' });
    const options = within(group).getAllByRole('radio');
    expect(options.map((o) => o.textContent)).toEqual(['System', 'Light', 'Dark']);
    const chosen = () =>
      options.filter((o) => o.getAttribute('aria-checked') === 'true').map((o) => o.textContent);
    expect(chosen()).toEqual(['System']);

    await user.click(within(group).getByRole('radio', { name: 'Dark' }));
    expect(chosen()).toEqual(['Dark']);
    expect(document.documentElement.classList.contains('dark')).toBe(true);
    expect(localStorage.getItem(THEME_KEY)).toBe('dark');
  });

  it('is changed with the arrow keys', async () => {
    const { user } = renderWithApp(<ThemeSwitch />);
    await user.tab();
    expect(document.activeElement?.textContent).toBe('System');
    await user.keyboard('{ArrowRight}{ArrowRight}');
    expect(localStorage.getItem(THEME_KEY)).toBe('dark');
  });
});
