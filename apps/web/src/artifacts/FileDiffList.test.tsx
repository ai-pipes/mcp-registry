import type { FileDiff } from '@mcp/contracts';
import { screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vite-plus/test';
import { strings } from '@/strings.ts';
import { renderWithApp } from '../../test/setup.ts';
import { FileDiffList } from './FileDiffList.tsx';

const patch = [
  'Index: SKILL.md',
  '===================================================================',
  '--- SKILL.md',
  '+++ SKILL.md',
  '@@ -1,2 +1,2 @@',
  ' # Title',
  '-old <script>alert(1)</script>',
  '+new line',
  '',
].join('\n');

/** The text of each row of a file card: old number, new number, mark, text. */
function rows(card: HTMLElement): string[][] {
  return [...card.querySelectorAll('[data-diff-line]')].map((row) =>
    [...row.children].map((c) => c.textContent ?? ''),
  );
}

const NOT_TEXT = 'There are no lines to show: this file, or an earlier version of it, is not text.';

const of = (status: FileDiff['status'], n: number): FileDiff[] =>
  Array.from({ length: n }, (_, i) => ({ path: `${status}${i}`, status, patch: null }));

describe('<FileDiffList>', () => {
  it('sums up the files, and says nothing of what there is none of', () => {
    const { unmount } = renderWithApp(
      <FileDiffList
        diffs={[
          ...of('added', 1),
          ...of('modified', 2),
          ...of('removed', 1),
          ...of('unchanged', 2),
        ]}
      />,
    );
    expect(
      screen.getByText('1 file added, 2 files changed, 1 file removed, 2 files did not change'),
    ).toBeTruthy();
    unmount();
    renderWithApp(<FileDiffList diffs={of('added', 2)} />);
    expect(screen.getByText('2 files added')).toBeTruthy();
  });

  it('counts the lines of a text file', () => {
    const lines = '@@ -1,2 +1,4 @@\n a\n-b\n+c\n+d\n+e\n';
    renderWithApp(<FileDiffList diffs={[{ path: 'a.md', status: 'modified', patch: lines }]} />);
    expect(screen.getByRole('region', { name: 'a.md' }).textContent).toContain('+3 −1');
  });

  it('shows added and removed lines with numbers, a binary change, a too-large file and what happened to how many', () => {
    const diffs: FileDiff[] = [
      { path: 'SKILL.md', status: 'modified', patch },
      { path: 'img/logo.png', status: 'added', patch: null },
      { path: 'big.txt', status: 'removed', patch: null, tooLarge: true },
      { path: 'a.md', status: 'unchanged', patch: null },
      { path: 'b.md', status: 'unchanged', patch: null },
    ];
    const { container } = renderWithApp(<FileDiffList diffs={diffs} />);
    expect(
      screen.getByText('1 file added, 1 file changed, 1 file removed, 2 files did not change'),
    ).toBeTruthy();

    const skill = screen.getByRole('region', { name: 'SKILL.md' });
    expect(within(skill).getByText('Changed')).toBeTruthy();
    expect(within(skill).getByText('+1').parentElement?.textContent).toBe('+1 −1');
    expect(within(skill).getByText('@@ -1,2 +1,2 @@')).toBeTruthy();
    expect(rows(skill)).toEqual([
      ['1', '1', ' ', '# Title'],
      ['2', '', '-', 'old <script>alert(1)</script>'],
      ['', '2', '+', 'new line'],
    ]);
    expect(skill.querySelector('[data-diff-line="add"]')?.className).toContain('diff-line-add');
    expect(skill.querySelector('[data-diff-line="del"]')?.className).toContain('diff-line-del');
    expect(container.querySelector('script')).toBeNull();

    const binary = screen.getByRole('region', { name: 'img/logo.png' });
    expect(within(binary).getByText('Added')).toBeTruthy();
    expect(within(binary).getByText(NOT_TEXT)).toBeTruthy();
    expect(binary.textContent).not.toMatch(/[+−]\d|it changed/);

    const big = screen.getByRole('region', { name: 'big.txt' });
    expect(within(big).getByText('Removed')).toBeTruthy();
    expect(within(big).getByText(strings.diff.tooLarge)).toBeTruthy();
    expect(within(big).queryByText(NOT_TEXT)).toBeNull();
    expect(big.textContent).not.toMatch(/[+−]\d/);

    expect(screen.queryByRole('region', { name: 'a.md' })).toBeNull();
    expect(screen.queryByText(strings.diff.noChanges)).toBeNull();
  });

  it.each(['added', 'removed'] as const)('says that a text file that was %s is empty', (status) => {
    // What the server sends for it: the names of the files and no lines.
    const empty = 'Index: a.txt\n===\n--- a.txt\n+++ a.txt\n';
    renderWithApp(<FileDiffList diffs={[{ path: 'a.txt', status, patch: empty }]} />);
    const card = screen.getByRole('region', { name: 'a.txt' });
    expect(within(card).getByText('This file is empty.')).toBeTruthy();
    expect(card.textContent).not.toMatch(/[+−]\d/);
  });

  it('shows hidden characters of lines and paths as code points', () => {
    const hidden = '@@ -0,0 +1,1 @@\n+run \u202Ethis\u200B\n';
    const { container } = renderWithApp(
      <FileDiffList diffs={[{ path: 'a\u200Bb.md', status: 'added', patch: hidden }]} />,
    );
    expect([...container.querySelectorAll('mark')].map((m) => m.textContent)).toEqual([
      'U+200B',
      'U+202E',
      'U+200B',
    ]);
    expect(rows(container)).toEqual([['', '1', '+', 'run U+202EthisU+200B']]);
  });

  it('says so when no file changed', () => {
    renderWithApp(<FileDiffList diffs={[{ path: 'a.md', status: 'unchanged', patch: null }]} />);
    expect(screen.getByText(strings.diff.noChanges)).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'a.md' })).toBeNull();
  });

  it('says so for an empty diff', () => {
    renderWithApp(<FileDiffList diffs={[]} />);
    expect(screen.getByText(strings.diff.noChanges)).toBeTruthy();
  });
});
