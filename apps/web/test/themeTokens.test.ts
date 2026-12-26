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

/** Set once, from the brand colour, for both themes: the diagram of Home is dark in both. */
const DIAGRAM: Record<string, string> = {
  diagram: 'color-mix(in oklab, var(--brand) 38%, #0f1013)',
  'diagram-row': 'color-mix(in oklab, var(--brand) 20%, #0f1013)',
  'diagram-tile': 'color-mix(in oklab, var(--brand) 44%, #0f1013)',
};

/** On the diagram everything has the colours of the dark theme, whatever the theme of the page is. */
const DIAGRAM_TEXT_PAIRS: [text: string, on: string][] = [
  ['foreground', 'diagram-row'],
  ['foreground', 'diagram-tile'],
  ['muted-foreground', 'diagram-row'],
  ['success', 'diagram-row'],
  ['warning', 'diagram-row'],
];

/** The lines and the mark, the focus ring (also outside a row) and the edge of a button. */
const DIAGRAM_SHAPES: [shape: string, on: string][] = [
  ['foreground', 'diagram'],
  ['foreground', 'diagram-tile'],
  ['muted-foreground', 'diagram'],
  ['warning', 'diagram'],
  ['ring', 'diagram'],
  ['ring', 'diagram-row'],
  ['primary', 'diagram-row'],
];

const RADII: Record<string, string> = {
  sm: 'min(var(--radius), 9px)',
  md: 'min(var(--radius), 14px)',
  lg: 'min(var(--radius), 16px)',
  xl: 'var(--radius)',
  '2xl': 'var(--radius)',
  '3xl': 'var(--radius)',
  '4xl': 'var(--radius-control)',
};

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
  ['brand-text', 'brand-muted'],
];

const channels = (hex: string) => [1, 3, 5].map((i) => Number.parseInt(hex.slice(i, i + 2), 16));
const toLinear = (v: number) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
const toGamma = (v: number) => (v <= 0.0031308 ? v * 12.92 : 1.055 * v ** (1 / 2.4) - 0.055);
const multiply = (m: number[][], v: number[]) =>
  m.map((row) => row.reduce((sum, k, i) => sum + k * (v[i] ?? 0), 0));

// https://bottosson.github.io/posts/oklab/
const RGB_TO_LMS = [
  [0.4122214708, 0.5363325363, 0.0514459929],
  [0.2119034982, 0.6806995451, 0.1073969566],
  [0.0883024619, 0.2817188376, 0.6299787005],
];
const LMS_TO_RGB = [
  [4.0767416621, -3.3077115913, 0.2309699292],
  [-1.2684380046, 2.6097574011, -0.3413193965],
  [-0.0041960863, -0.7034186147, 1.707614701],
];

/** `color-mix(in oklab, a share, b)`. Mixing in LMS' is the same: Lab is a linear map of it. */
function mix(a: string, share: number, b: string): string {
  const lms = (hex: string) =>
    multiply(
      RGB_TO_LMS,
      channels(hex).map((v) => toLinear(v / 255)),
    ).map(Math.cbrt);
  const [x, y] = [lms(a), lms(b)];
  const mixed = x.map((v, i) => (v * share + (y[i] ?? 0) * (1 - share)) ** 3);
  const rgb = multiply(LMS_TO_RGB, mixed).map((v) =>
    Math.round(Math.min(1, Math.max(0, toGamma(v))) * 255),
  );
  return `#${rgb.map((v) => v.toString(16).padStart(2, '0')).join('')}`;
}

/** The `#rrggbb` a token's value stands for; a mix of a token with a plain colour is computed. */
function colour(theme: Theme, name: string): string {
  // As in the cascade: what `.dark` does not set comes from `:root`.
  const value = themes[theme].get(`--${name}`) ?? themes.light.get(`--${name}`) ?? 'missing';
  const parts = /^color-mix\(in oklab, var\(--([\w-]+)\) (\d+)%, (#[\da-f]+)\)$/.exec(value);
  if (!parts) return value;
  const [, token = '', share = '', other = ''] = parts;
  const full = other.length === 4 ? other.replace(/[\da-f]/g, '$&$&') : other;
  return mix(colour(theme, token), Number(share) / 100, full);
}

/** WCAG relative luminance of a `#rrggbb` colour. */
function luminance(hex: string): number {
  if (!/^#[\da-f]{6}$/.test(hex)) throw new Error(`not a #rrggbb colour: ${hex}`);
  const [r = 0, g = 0, b = 0] = channels(hex).map((v) => toLinear(v / 255));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [x, y] = [luminance(a), luminance(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

/** Every value a variable gets anywhere in the file. */
const valuesOf = (name: string) =>
  [...css.matchAll(new RegExp(`(?<![\\w-])--${name}:\\s*([^;]+);`, 'g'))].map((m) => m[1]);

describe('the theme as a whole', () => {
  const tailwind = declarations('@theme inline');

  it('each colour class shows the variable of its own name', () => {
    const colours = [...tailwind].filter(([name]) => name.startsWith('--color-'));
    const names = colours.map(([name]) => name.slice('--color-'.length));
    expect(names).toEqual(
      expect.arrayContaining([...TOKENS.flatMap(([tokens]) => tokens), ...Object.keys(DIAGRAM)]),
    );
    expect(colours).toEqual(names.map((name) => [`--color-${name}`, `var(--${name})`]));
  });

  it.each(TOKENS.flatMap(([names]) => names))('--%s is set once in each theme', (name) => {
    expect(valuesOf(name)).toEqual([themes.light.get(`--${name}`), themes.dark.get(`--${name}`)]);
  });

  it.each(Object.entries(DIAGRAM))('--%s is %s in both themes', (name, value) => {
    expect(valuesOf(name)).toEqual([value]);
    expect(themes.light.get(`--${name}`)).toBe(value);
  });

  it('the radii are those of the design', () => {
    expect(valuesOf('radius')).toEqual(['1.375rem']);
    expect(valuesOf('radius-control')).toEqual(['999px']);
    for (const [size, radius] of Object.entries(RADII)) {
      expect(valuesOf(`radius-${size}`)).toEqual([radius]);
    }
  });
});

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
    expect(contrast(colour(theme, text), colour(theme, on))).toBeGreaterThanOrEqual(4.5);
  });

  // The theme gives the brand colour of the diagram, the dark theme gives what is on it.
  it.each(DIAGRAM_TEXT_PAIRS)('on the diagram %s is readable on %s', (text, on) => {
    expect(contrast(colour('dark', text), colour(theme, on))).toBeGreaterThanOrEqual(4.5);
  });

  it.each(DIAGRAM_SHAPES)('on the diagram %s is visible on %s', (shape, on) => {
    expect(contrast(colour('dark', shape), colour(theme, on))).toBeGreaterThanOrEqual(3);
  });

  it('the border of a field is visible on the page', () => {
    expect(contrast(colour(theme, 'input'), colour(theme, 'background'))).toBeGreaterThanOrEqual(3);
  });

  it('native controls follow the theme', () => {
    expect(themes[theme].get('color-scheme')).toBe(theme);
  });
});
