import type { AdminTool } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { adminTool } from '../../../test/fixtures.ts';
import { filterTools, toolEffects } from './toolList.ts';

const ANY = { effect: '', seen: '', rule: '', checks: '' };
const TOOLS: AdminTool[] = [
  adminTool('issue_create', { annotations: { destructiveHint: true } }),
  adminTool('issue_list', { annotations: { readOnlyHint: true }, title: 'Every Ticket' }),
  adminTool('repo_drop', { access: { kind: 'groups', groups: ['dev'] } }),
  adminTool('repo_secret', { hidden: true, checks: { high: 0, warnings: 1, findings: [] } }),
  adminTool('repo_edit', { annotations: { readOnlyHint: false } }),
];
const names = (q: string, f: Partial<typeof ANY> = {}) =>
  filterTools(TOOLS, q, { ...ANY, ...f }).map((tool) => tool.name);

describe('filterTools', () => {
  it.each([
    [' ISSUE ', ['issue_create', 'issue_list']],
    ['ticket', ['issue_list']],
    ['does repo_d', ['repo_drop']],
    // Not across two of the texts.
    ['repo_drop does', []],
    ['zzz', []],
  ])('finds "%s" by name, title or description', (q, found) => {
    expect(names(q)).toEqual(found);
  });

  it.each([
    [{ effect: 'reads' }, ['issue_list']],
    [{ effect: 'deletes' }, ['issue_create']],
    [{ effect: 'unsaid' }, ['repo_drop', 'repo_secret']],
    [{ seen: 'hidden' }, ['repo_secret']],
    [{ seen: 'seen' }, ['issue_create', 'issue_list', 'repo_drop', 'repo_edit']],
    [{ rule: 'own' }, ['repo_drop']],
    [{ rule: 'same' }, ['issue_create', 'issue_list', 'repo_secret', 'repo_edit']],
    [{ checks: 'found' }, ['repo_secret']],
    [{ effect: 'unsaid', seen: 'seen' }, ['repo_drop']],
  ])('filters by %o', (filters, found) => {
    expect(names('', filters)).toEqual(found);
  });
});

it.each([
  [{}, ['unsaid']],
  [{ readOnlyHint: true }, ['reads']],
  [{ destructiveHint: true }, ['deletes']],
  [{ readOnlyHint: true, destructiveHint: true }, ['reads', 'deletes']],
  [{ readOnlyHint: false }, ['changes']],
  [{ destructiveHint: false }, ['changes']],
])('what the server says with %o', (annotations, effects) => {
  expect(toolEffects({ annotations })).toEqual(effects);
});
