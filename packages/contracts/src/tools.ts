import { z } from 'zod';
import { ContentChecks } from './artifacts.ts';
import { AccessInput } from './servers.ts';

export const ToolAnnotations = z.object({
  readOnlyHint: z.boolean().optional(),
  destructiveHint: z.boolean().optional(),
  idempotentHint: z.boolean().optional(),
  openWorldHint: z.boolean().optional(),
});

/** A tool as a member sees it in the catalog: no schemas, no server config. */
export const CatalogTool = z.object({
  ref: z.string(),
  title: z.string().nullable(),
  description: z.string(),
  annotations: ToolAnnotations,
});
export type CatalogTool = z.infer<typeof CatalogTool>;

export const CatalogServer = z.object({
  slug: z.string(),
  name: z.string(),
  description: z.string(),
  tools: z.array(CatalogTool),
});
export type CatalogServer = z.infer<typeof CatalogServer>;

/** `GET /api/catalog` */
export const CatalogResponse = z.array(CatalogServer);
export type CatalogResponse = z.infer<typeof CatalogResponse>;

/**
 * Admin view of a tool: hidden ones are listed too. `checks` is there only when the content checks
 * found something; a finding's `path` is the tool's field (`description`, `inputSchema`...), its
 * `line` is null.
 */
export const AdminTool = CatalogTool.extend({
  name: z.string(),
  inputSchema: z.record(z.string(), z.unknown()),
  outputSchema: z.record(z.string(), z.unknown()).nullable(),
  hidden: z.boolean(),
  /** The tool's own access rule, which narrows the server's; absent: the server's access applies. */
  access: AccessInput.optional(),
  checks: ContentChecks.optional(),
});
export type AdminTool = z.infer<typeof AdminTool>;

export const AdminToolList = z.array(AdminTool);

/** `PUT /api/servers/:slug/tools/:name/hidden` */
export const SetHiddenRequest = z.object({ hidden: z.boolean() });
export type SetHiddenRequest = z.infer<typeof SetHiddenRequest>;

/** Tool names of one server in a batch request. */
const ToolNames = z.array(z.string()).min(1).max(500);

/** `PUT /api/servers/:slug/tools/hidden`: all of them or, on any refusal, none. */
export const SetToolsHiddenRequest = z.object({ tools: ToolNames, hidden: z.boolean() });
export type SetToolsHiddenRequest = z.infer<typeof SetToolsHiddenRequest>;

/** `PUT /api/servers/:slug/tools/access`: `null` (or kind `all`) removes the tools' own rules. */
export const SetToolsAccessRequest = z.object({ tools: ToolNames, access: AccessInput.nullable() });
export type SetToolsAccessRequest = z.infer<typeof SetToolsAccessRequest>;
