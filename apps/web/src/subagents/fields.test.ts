import { describe, expect, it } from 'vite-plus/test';
import { subagentFields } from './fields.ts';

describe('subagentFields', () => {
  it('falls back to inherit-all, inherit and no skills for missing keys', () => {
    expect(subagentFields({})).toEqual({ tools: null, model: 'inherit', skills: [] });
  });

  it('reads tools null as inherit-all and keeps lists', () => {
    expect(subagentFields({ tools: null, model: 'opus', skills: ['a', 'b'] })).toEqual({
      tools: null,
      model: 'opus',
      skills: ['a', 'b'],
    });
    expect(subagentFields({ tools: ['Read', 'Grep'], model: 'haiku' })).toEqual({
      tools: ['Read', 'Grep'],
      model: 'haiku',
      skills: [],
    });
    expect(subagentFields({ tools: [] }).tools).toEqual([]);
  });

  it('falls back per field when a value has the wrong shape', () => {
    expect(subagentFields({ tools: 'Read', model: 'gpt', skills: [1] })).toEqual({
      tools: null,
      model: 'inherit',
      skills: [],
    });
    expect(subagentFields({ tools: ['Read'], model: 'sonnet', skills: 'x' })).toEqual({
      tools: ['Read'],
      model: 'sonnet',
      skills: [],
    });
  });
});
