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

describe('<FileDiffList>', () => {
  it('shows added and removed lines with numbers, a binary change, a too-large file and the unchanged count', () => {
    const diffs: FileDiff[] = [
      { path: 'SKILL.md', status: 'modified', patch },
      { path: 'img/logo.png', status: 'added', patch: null },
      { path: 'big.txt', status: 'removed', patch: null, tooLarge: true },
      { path: 'a.md', status: 'unchanged', patch: null },
      { path: 'b.md', status: 'unchanged', patch: null },
    ];
    const { container } = renderWithApp(<FileDiffList diffs={diffs} />);

    const skill = screen.getByRole('region', { name: 'SKILL.md' });
    expect(within(skill).getByText(strings.diff.status.modified)).toBeTruthy();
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
    expect(within(binary).getByText(strings.diff.status.added)).toBeTruthy();
    expect(within(binary).getByText(strings.diff.binaryChanged)).toBeTruthy();

    const big = screen.getByRole('region', { name: 'big.txt' });
    expect(within(big).getByText(strings.diff.status.removed)).toBeTruthy();
    expect(within(big).getByText(strings.diff.tooLarge)).toBeTruthy();
    expect(within(big).queryByText(strings.diff.binaryChanged)).toBeNull();

    expect(screen.queryByRole('region', { name: 'a.md' })).toBeNull();
    expect(screen.getByText(strings.diff.unchangedFiles(2))).toBeTruthy();
    expect(screen.queryByText(strings.diff.noChanges)).toBeNull();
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
