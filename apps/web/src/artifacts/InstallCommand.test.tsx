import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vite-plus/test';
import { renderWithApp } from '../../test/setup.ts';
import { InstallCommand } from './InstallCommand.tsx';

const command = () => document.querySelector('code')?.textContent;
const says = () => document.body.textContent;
const REFUSES = /installer (does not take|refuses)/;

async function choose(agent: string, slug: string, tools: string[] | null) {
  const { user } = renderWithApp(<InstallCommand subagent={{ slug, tools }} />);
  await user.click(screen.getByRole('radio', { name: agent }));
}

describe('<InstallCommand> of one subagent', () => {
  it('names it, and does not speak of a choice among several', () => {
    renderWithApp(<InstallCommand subagent={{ slug: 'reviewer', tools: null }} />);
    expect(command()).toBe('skills-registry subagent install reviewer');
    expect(says()).toContain('Install it from your terminal:');
    expect(says()).not.toContain('Install one');
  });

  it.each([
    ['Codex', 'codex', '.codex/agents'],
    ['OpenCode', 'opencode', '.opencode/agents'],
    ['Cursor', 'cursor', '.cursor/agents'],
  ])('with every tool has a command for %s and nothing about refusals', async (name, flag, dir) => {
    await choose(name, 'reviewer', null);
    expect(command()).toBe(`skills-registry subagent install reviewer -a ${flag}`);
    expect(says()).toContain(`Goes into ${dir} of the project you are in`);
    expect(says()).not.toMatch(REFUSES);
    expect(says()).not.toContain('takes only');
  });

  it.each([
    ['Codex', 'worker', 'Codex has an agent of its own called worker'],
    ['Cursor', 'debug-agent', 'Cursor would take debug-agent for an agent of its own'],
  ])('says why %s does not get one with the name of its own agent', async (name, slug, why) => {
    await choose(name, slug, null);
    expect(command()).toBeUndefined();
    expect(screen.queryByRole('button', { name: 'Copy the command' })).toBeNull();
    expect(says()).toContain(why);
    expect(says()).not.toContain('Goes into');
    expect(says()).not.toContain('tools');
  });

  it.each([
    ['Codex', ['Read'], 'Codex cannot limit the tools of one agent'],
    ['Cursor', ['Read'], "Cursor does not keep to a subagent's list of tools"],
    // A list with nothing in it is a limit too.
    ['Codex', [], 'Codex cannot limit the tools of one agent'],
  ])('says why %s does not get one with a list of tools', async (name, tools, why) => {
    // The installer looks at the tools before the name.
    await choose(name, 'worker', tools);
    expect(command()).toBeUndefined();
    expect(says()).toContain(why);
    expect(says()).not.toContain('of its own');
  });

  it('for OpenCode a list of tools leaves the command, with what may be refused', async () => {
    await choose('OpenCode', 'reviewer', ['Read']);
    expect(command()).toBe('skills-registry subagent install reviewer -a opencode');
    expect(says()).toContain(
      'This subagent has a list of tools: if OpenCode does not know one of them, the installer refuses the subagent and names that tool.',
    );
  });

  it('for Claude Code a list of tools changes nothing', () => {
    renderWithApp(<InstallCommand subagent={{ slug: 'worker', tools: ['Read'] }} />);
    expect(command()).toBe('skills-registry subagent install worker');
    expect(says()).not.toMatch(REFUSES);
    expect(says()).not.toContain('list of tools');
  });

  it('for another agent says what to do with the text on the page', async () => {
    await choose('Another agent', 'reviewer', ['Read']);
    expect(command()).toBeUndefined();
    expect(says()).toContain('The installer does not know other agents. Copy the text below');
    expect(says()).not.toContain('open one here');
  });
});
