import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vite-plus/test';

// The approved palette. A page is recoloured by changing these variables only, so their values and
// the readability of every text on its background are checked here, in both themes.
const css = readFileSync(join(import.meta.dirname, '../src/styles/global.css'), 'utf8');

type Theme = 'light' | 'dark';
const SELECTORS: Record<Theme, string> = { light: ':root', dark: '.dark' };

/** The declarations of a top-level block, by name. */
function declarations(selector: string): Map<string, string> {
  const start = css.indexOf(`\n${selector} {\n`);
  if (start === -1) throw new Error(`no ${selector} block in global.css`);
  const block = css.slice(start, css.indexOf('\n}', start));
  return new Map(
    [...block.matchAll(/^\s*([\w-]+):\s*([^;]+);/gm)].map((m) => [m[1] ?? '', m[2] ?? '']),
  );
}

const themes: Record<Theme, Map<string, string>> = {
  light: declarations(SELECTORS.light),
  dark: declarations(SELECTORS.dark),
};

const TOKENS: [names: string[], light: string, dark: string][] = [
  [['background'], '#ffffff', '#131415'],
  [['card', 'popover'], '#ffffff', '#1a1b1d'],
  [['muted', 'secondary', 'accent'], '#f4f5f6', '#242628'],
  [
    [
      'foreground',
      'card-foreground',
      'popover-foreground',
      'secondary-foreground',
      'accent-foreground',
    ],
    '#141414',
    '#efefef',
  ],
  [['muted-foreground'], '#646464', '#a8a9ab'],
  [['primary'], '#141414', '#efefef'],
  [['primary-foreground'], '#ffffff', '#131415'],
  [['border'], '#e9e9ea', '#303234'],
  [['input'], '#8a8a8c', '#7b7d80'],
  [['destructive'], '#c02626', '#ff8f86'],
  [['destructive-muted'], '#fde9e7', '#3d1a18'],
  [['success'], '#137a46', '#5fd397'],
  [['success-muted'], '#e4f5ea', '#16301f'],
  [['warning'], '#935400', '#f3b554'],
  [['warning-muted'], '#fdf0d8', '#38290d'],
  [['brand'], '#4f46e5', '#5d55e7'],
  [['brand-foreground'], '#ffffff', '#ffffff'],
  [['brand-text', 'ring'], '#4f46e5', '#9590ef'],
  [
    ['brand-muted'],
    'color-mix(in oklab, var(--brand) 9%, #fff)',
    'color-mix(in oklab, var(--brand) 22%, #17181a)',
  ],
];

const TEXT_PAIRS: [text: string, on: string][] = [
  ['foreground', 'background'],
  ['muted-foreground', 'background'],
  ['muted-foreground', 'card'],
  ['muted-foreground', 'muted'],
  ['primary-foreground', 'primary'],
  ['brand-foreground', 'brand'],
  ['brand-text', 'background'],
  ['success', 'card'],
  ['warning', 'card'],
  ['destructive', 'card'],
  ['foreground', 'success-muted'],
  ['foreground', 'warning-muted'],
  ['foreground', 'destructive-muted'],
  ['success', 'success-muted'],
  ['warning', 'warning-muted'],
  ['destructive', 'destructive-muted'],
];

/** WCAG relative luminance of a `#rrggbb` colour. */
function luminance(hex: string): number {
  if (!/^#[\da-f]{6}$/.test(hex)) throw new Error(`not a #rrggbb colour: ${hex}`);
  const [r = 0, g = 0, b = 0] = [1, 3, 5].map((i) => {
    const v = Number.parseInt(hex.slice(i, i + 2), 16) / 255;
    return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [x, y] = [luminance(a), luminance(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

describe.each(['light', 'dark'] as const)('%s theme', (theme) => {
  const value = (name: string) => themes[theme].get(`--${name}`) ?? 'missing';

  it.each(
    TOKENS.flatMap(([names, light, dark]) =>
      names.map((name): [string, string] => [name, theme === 'light' ? light : dark]),
    ),
  )('--%s is %s', (name, expected) => {
    expect(value(name)).toBe(expected);
  });

  it.each(TEXT_PAIRS)('%s is readable on %s', (text, on) => {
    expect(contrast(value(text), value(on))).toBeGreaterThanOrEqual(4.5);
  });

  it('the border of a field is visible on the page', () => {
    expect(contrast(value('input'), value('background'))).toBeGreaterThanOrEqual(3);
  });

  it('native controls follow the theme', () => {
    expect(themes[theme].get('color-scheme')).toBe(theme);
  });
});
