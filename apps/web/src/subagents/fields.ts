import { z } from 'zod';

const SubagentModel = z.enum(['inherit', 'sonnet', 'opus', 'haiku']);
export type SubagentModel = z.infer<typeof SubagentModel>;

const Fields = z.object({
  tools: z.array(z.string()).nullable().catch(null),
  model: SubagentModel.catch('inherit'),
  skills: z.array(z.string()).catch([]),
});

/** The subagent's own frontmatter of a version; `tools: null` means all tools. */
export function subagentFields(fields: Record<string, unknown>): {
  tools: string[] | null;
  model: SubagentModel;
  skills: string[];
} {
  return Fields.parse(fields);
}
