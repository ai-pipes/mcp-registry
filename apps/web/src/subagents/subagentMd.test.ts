import { describe, expect, it } from 'vite-plus/test';
import {
  BUILTIN_TOOL,
  emptySubagentForm,
  isToolName,
  MCP_TOOL,
  MAX_SUBAGENT_MD_BYTES,
  parseSubagentForm,
  serializeSubagentForm,
  type SubagentForm,
} from './subagentMd.ts';

const base: SubagentForm = {
  name: 'devops',
  description: 'Use for Dockerfiles.',
  model: 'inherit',
  tools: null,
  skills: [],
  body: 'You are the DevOps engineer.\n',
};

describe('serializeSubagentForm', () => {
  it('serializes only the fields that differ from the defaults and parses back to the same form', () => {
    expect(serializeSubagentForm(base)).toBe(
      '---\nname: "devops"\ndescription: "Use for Dockerfiles."\n---\nYou are the DevOps engineer.\n',
    );
    expect(parseSubagentForm(serializeSubagentForm(base))).toEqual({ ok: true, value: base });

    const full: SubagentForm = {
      ...base,
      tools: ['Read', 'mcp__github__create_pull_request'],
      model: 'sonnet',
      skills: ['release-runbook'],
    };
    expect(serializeSubagentForm(full)).toBe(
      [
        '---',
        'name: "devops"',
        'description: "Use for Dockerfiles."',
        'tools:',
        '  - "Read"',
        '  - "mcp__github__create_pull_request"',
        'model: "sonnet"',
        'skills:',
        '  - "release-runbook"',
        '---',
        'You are the DevOps engineer.\n',
      ].join('\n'),
    );
    expect(parseSubagentForm(serializeSubagentForm(full))).toEqual({ ok: true, value: full });
  });

  it('quotes a description YAML would misread and keeps a long one on one line', () => {
    const tricky = { ...base, description: `yes: ${'x'.repeat(120)} # not a comment` };
    const text = serializeSubagentForm(tricky);
    expect(text.split('\n')).toHaveLength(6); // ---, name, description, ---, body line, ''
    expect(parseSubagentForm(text)).toEqual({ ok: true, value: tricky });
  });

  it.each(['0b101', '0B1', '1_000'])(
    'quotes %j wherever it goes, so the server reads a string',
    (value) => {
      const form = { ...base, name: value, description: value, skills: [value] };
      const text = serializeSubagentForm(form);
      expect(text).toContain(`name: "${value}"`);
      expect(text).toContain(`description: "${value}"`);
      expect(text).toContain(`  - "${value}"`);
    },
  );

  it('emptySubagentForm names the subagent and inherits everything', () => {
    expect(emptySubagentForm('a')).toEqual({
      name: 'a',
      description: '',
      model: 'inherit',
      tools: null,
      skills: [],
      body: '',
    });
  });
});

describe('parseSubagentForm', () => {
  it('reads a BOM and CRLF text like the server, the body verbatim after the block', () => {
    expect(parseSubagentForm('﻿---\r\nname: a\r\ndescription: d\r\n---\r\nhi\r\n')).toEqual({
      ok: true,
      value: { ...emptySubagentForm('a'), description: 'd', body: 'hi\n' },
    });
  });

  it.each([
    ['---\nname: a\ndescription: d\ncolor: red\n---\n', 'unknown frontmatter key "color"'],
    ['---\nname: a\ndescription: d\nzeta: 1\nalpha: 2\n---\n', 'unknown frontmatter key "alpha"'],
    [
      '---\nname: a\ndescription: d\nmodel: gpt\n---\n',
      'frontmatter "model" must be one of inherit, sonnet, opus, haiku',
    ],
    [
      '---\nname: a\ndescription: d\ntools: [read]\n---\n',
      'frontmatter "tools" has an invalid tool name "read"',
    ],
    ['---\nname: a\ndescription: d\ntools: []\n---\n', 'frontmatter "tools" must not be empty'],
    [
      '---\nname: a\ndescription: d\ntools: 1\n---\n',
      'frontmatter "tools" must be a list of strings or a comma-separated string',
    ],
    [
      '---\nname: a\ndescription: d\ntools:\n---\n',
      'frontmatter "tools" must be a list of strings or a comma-separated string',
    ],
    ['---\nname: a\ndescription: d\ntools: ""\n---\n', 'frontmatter "tools" must not be empty'],
    [
      '---\nname: a\ndescription: d\ntools: Read,,Grep\n---\n',
      'frontmatter "tools" has an empty entry',
    ],
    [
      '---\nname: a\ndescription: d\ntools: Read, Grep,\n---\n',
      'frontmatter "tools" has an empty entry',
    ],
    [
      '---\nname: a\ndescription: d\ntools: Read, Read\n---\n',
      'frontmatter "tools" has duplicates',
    ],
    [
      '---\nname: a\ndescription: d\ntools: Read, grep\n---\n',
      'frontmatter "tools" has an invalid tool name "grep"',
    ],
    [
      '---\nname: a\ndescription: d\nskills: a,,b\n---\n',
      'frontmatter "skills" has an empty entry',
    ],
    [
      '---\nname: a\ndescription: d\nskills: a, Bad\n---\n',
      'frontmatter "skills" has an invalid slug "Bad"',
    ],
    [
      '---\nname: a\ndescription: d\ntools: [Read, Read]\n---\n',
      'frontmatter "tools" has duplicates',
    ],
    [
      `---\nname: a\ndescription: d\nskills: [${Array.from({ length: 21 }, (_, i) => `s${i}`).join(', ')}]\n---\n`,
      'frontmatter "skills" has more than 20 entries',
    ],
    [
      '---\nname: a\ndescription: d\nskills: [Bad]\n---\n',
      'frontmatter "skills" has an invalid slug "Bad"',
    ],
    ['---\ndescription: d\n---\n', 'frontmatter "name" must be a non-empty string'],
    [
      '---\nname: a\ndescription: " "\n---\n',
      'frontmatter "description" must be a non-empty string',
    ],
    [
      `---\nname: a\ndescription: ${'é'.repeat(1025)}\n---\n`,
      'frontmatter "description" exceeds 1024 characters',
    ],
    ['no frontmatter\n', 'SUBAGENT.md must start with a frontmatter block delimited by ---'],
    // Plain scalars the server's yaml.v3 decodes as numbers, not strings.
    ['---\nname: 0b101\ndescription: d\n---\n', 'frontmatter "name" must be a non-empty string'],
    [
      '---\nname: a\ndescription: 1_000\n---\n',
      'frontmatter "description" must be a non-empty string',
    ],
    [
      '---\nname: a\ndescription: d\nskills: [0B1]\n---\n',
      'frontmatter "skills" must be a list of strings or a comma-separated string',
    ],
    [
      '---\nname: a\ndescription: d\nmodel: 0x_1f\n---\n',
      'frontmatter "model" must be one of inherit, sonnet, opus, haiku',
    ],
    ['---\n- a\n---\n', 'frontmatter must be a YAML mapping'],
  ])('refuses %j', (text, error) => expect(parseSubagentForm(text)).toEqual({ ok: false, error }));

  it.each([
    ['Read', ['Read']],
    ['Read, Grep', ['Read', 'Grep']],
    ['mcp__srv__tool, Read', ['mcp__srv__tool', 'Read']],
    ['Read,Grep,Bash', ['Read', 'Grep', 'Bash']],
  ])('reads the comma-separated tools %j as Claude Code writes them', (tools, list) => {
    expect(parseSubagentForm(`---\nname: a\ndescription: d\ntools: ${tools}\n---\n`)).toEqual({
      ok: true,
      value: { ...emptySubagentForm('a'), description: 'd', tools: list },
    });
  });

  it('reads comma-separated skills, a blank string as none', () => {
    expect(parseSubagentForm('---\nname: a\ndescription: d\nskills: deploy, lint\n---\n')).toEqual({
      ok: true,
      value: { ...emptySubagentForm('a'), description: 'd', skills: ['deploy', 'lint'] },
    });
    expect(parseSubagentForm('---\nname: a\ndescription: d\nskills: " "\n---\n')).toEqual({
      ok: true,
      value: { ...emptySubagentForm('a'), description: 'd' },
    });
  });

  it('with partial, a blank name or description is let through to the form', () => {
    const empty = serializeSubagentForm(emptySubagentForm(''));
    expect(parseSubagentForm(empty).ok).toBe(false);
    expect(parseSubagentForm(empty, { partial: true })).toEqual({
      ok: true,
      value: emptySubagentForm(''),
    });
    expect(parseSubagentForm('---\nname: 1\ndescription: d\n---\n', { partial: true })).toEqual({
      ok: false,
      error: 'frontmatter "name" must be a non-empty string',
    });
  });

  it('with partial, what the form itself says is wrong is let through to it', () => {
    const long = 'x'.repeat(1025);
    expect(
      parseSubagentForm(`---\ndescription: ${long}\ntools: []\n---\n`, { partial: true }),
    ).toEqual({ ok: true, value: { ...emptySubagentForm(''), description: long, tools: [] } });
  });

  it('counts the description in characters, not bytes', () => {
    const text = `---\nname: a\ndescription: ${'é'.repeat(1024)}\n---\n`;
    expect(parseSubagentForm(text).ok).toBe(true);
  });

  it('reads a quoted number-like value as the string it is', () => {
    const text = '---\nname: "0b101"\ndescription: \'1_000\'\n---\n';
    expect(parseSubagentForm(text)).toEqual({
      ok: true,
      value: { ...emptySubagentForm('0b101'), description: '1_000' },
    });
  });

  it('accepts exactly 65 536 bytes and refuses 65 537', () => {
    const head = '---\nname: a\ndescription: d\n---\n';
    const fill = (n: number) => head + 'x'.repeat(n - head.length);
    expect(parseSubagentForm(fill(65_536)).ok).toBe(true);
    expect(parseSubagentForm(fill(65_537))).toEqual({
      ok: false,
      error: 'SUBAGENT.md exceeds 65536 bytes',
    });
  });

  it('refuses invalid YAML and a SUBAGENT.md over 64 KiB', () => {
    const bad = parseSubagentForm('---\nname: [a\n---\n');
    expect(bad.ok).toBe(false);
    expect(!bad.ok && bad.error).toMatch(/^SUBAGENT.md frontmatter is not valid YAML/);
    const big = `---\nname: a\ndescription: d\n---\n${'x'.repeat(MAX_SUBAGENT_MD_BYTES)}`;
    expect(parseSubagentForm(big)).toEqual({
      ok: false,
      error: 'SUBAGENT.md exceeds 65536 bytes',
    });
  });
});

describe('tool names', () => {
  it.each(['Read', 'WebFetch', 'Tool2'])('%s is a built-in tool name', (name) => {
    expect(BUILTIN_TOOL.test(name)).toBe(true);
    expect(isToolName(name)).toBe(true);
  });

  it.each(['mcp__srv__do', 'mcp__my-srv__do_it'])('%s is an MCP tool name', (name) => {
    expect(MCP_TOOL.test(name)).toBe(true);
    expect(isToolName(name)).toBe(true);
  });

  it.each(['read', 'Read Me', 'mcp__srv', 'mcp__srv__', 'mcp__s.v__do', ''])(
    '%j is no tool name',
    (name) => expect(isToolName(name)).toBe(false),
  );
});
