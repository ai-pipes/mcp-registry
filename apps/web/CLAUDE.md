# Web UI

React 19 SPA on Vite+, served by the Go server. UI kit: **shadcn/ui on Base UI; Radix is forbidden** (checked in the code and the lockfile). It talks to the server over HTTP only; shared types only through `@mcp/contracts`.

## Conventions

- `src/api` holds the typed client and the query hooks and imports no components. Responses are validated with the contract schemas.
- `src/components/ui` is generated: from `apps/web`, `pnpm dlx shadcn@4.23.0 add <name>` (`pnpm --filter ... dlx` does not work). Edit a generated file only with a `// changed: <why>` comment. Base UI takes `render={<Link />}`, not `asChild`.
- Own components only where shadcn has none; Tailwind and `cn()`, no CSS file but `src/styles/global.css`.
- Colours, radii and fonts are the theme variables there, with shadcn's names: a component never holds a colour of its own. `test/themeTokens.test.ts` checks their contrast.
- Light, dark or system is `src/lib/theme.ts`: kept in the browser only, applied before the first render, kept in step by the root route.
- All texts are English and live in `src/strings.ts` (the enterprise ones in `src/ee/strings.ts`). Success through `notify.success`; form errors under the field.
- `/connections` stays as a redirect to the Tools page: the server's sign-in callback and the agents' error messages send people there. The answer to a sign-in that began on Home goes on to Home (`signInPlace.ts`); the server does not know the difference.
- Every request keeps the session alive (`SESSION_IDLE_HOURS`), so a page that polls stops with `useIdleStop`.
- Admin pages sit under `RequireAdmin`, and a member's page never calls an admin route.

## Adding a page

In this order; `src/admin/servers/ServersPage.tsx` is the example.

1. A behaviour test with `renderWithApp` and msw (an unhandled request fails it), red first. An element is waited for up to 5 s (`test/setup.ts`), so prove that something does not appear by what must appear first, not by a wait that runs out.
2. The code: `src/<section>/XxxPage.tsx`, texts, data through `api` and TanStack Query, the route in `src/app/routes.tsx`, its place in the menu in `src/app/sections.ts` (a test fails for a route without a section), the page in `e2e/csp.spec.ts`. The browser flows (`e2e/flows`) that use the page change with it.
3. Its screenshots (below): both themes at 1280 and 390, and the loading, error and empty states once.
4. The owner approves the pictures; only then are they written and committed.

A list has filters and pages: `useListState` (`src/lib/listState.ts`) keeps them in the address, `ListFilters` and `ListPager` show them, `max-md:table-stacked` turns the rows into cards on a phone (a table with many columns does it by the width of its container). `ListPager` stays mounted when nothing is found, or the empty result is not announced.

A failed refresh keeps the earlier answer on the page: `useLoaded` gives it as `data`, and the latest one as `known`. What the page denies ("None", "Never", "Nothing found", "Cannot use") rests on `known` only. Who may use a server is decided by the server (`GET /api/users/{id}/servers`); `admin/users/access.ts` only puts its answer into words.

A part of a server is edited through `useServerPart` and saved through `useSavePart` (`admin/servers`). The version moves with the other parts, the secret and the status too, so a new version alone is never told as somebody else's change: only another value of the same part is. The request takes the other parts from the latest answer. The secret of a server is no part (`useSettingsEdit`): it is sent after the settings it goes with, in a mutation of its own, and not at all when they were not saved. It goes only where it was meant to when it was typed: to the place the person saw or chose. When somebody else moves that place and the form follows, the typed secret is dropped and the page says so; each save checks the same again before it sends anything, and reads the server anew right before the secret. That read, and the one after a refused edit, never goes through the server's query: a save cancels it, and a cancelled `fetchQuery` ends well with the old answer. An answer about a save never takes the place of one with a higher version.

A new server is one POST that also carries the secret and waits for the first load of the tools, so a proxy may cut its answer off although the server was added: the page then looks for the prefix and says only what it found (`useAddServer`). Its access starts with the administrator alone, by an owner decision for this page only; the API and the CLI have no default: a request always names the access.

A log has no total and is read by a cursor: `useLogPages`, `LogResults` and `TimeFilter` (`src/admin/log`). A new action of the audit log needs its words in `strings.audit.actions` and its place in `GROUPS`, and in `CHANGE_ACTIONS` when it is a change (`src/admin/audit/actions.ts`); no test compares them with the server, and without them the page shows the code and "All changes" and Overview leave the record out.

## Screenshots

- `pnpm visual` compares `visual/` (its own Vite entry, never in a product build) with `e2e/visual/__screenshots__` in a pinned browser image; `pnpm visual:update` rewrites the pictures. A changed picture is reviewed like code: never update one to get green, never raise `threshold` (one step of grey, the difference between processors) or `maxDiffPixels` or add retries.
- A page is added in `visual/main.tsx` under its real path, without `Layout`; under `/shell` the entry is the app itself, for pictures of the menu. Its answers are in `visual/data.ts` with fixed dates, its spec uses `e2e/visual/page.ts`. Any request the spec does not stub fails it.
- The gallery shows a component in every state. `data-show-focus` draws keyboard focus (a page has one real focus); an open popup is an example in `visual/OpenPopup.tsx`, shown in a frame of its own.
- `global.css` limits Tailwind to `src`, so classes used only in `visual/` or `test/` never reach the product; `visual/visual.css` adds its own.

## CSP

- No `<style>` elements, inline scripts or `eval`. Hence: `CSPProvider disableStyleElements` with Base UI's rules kept in `global.css`; zod runs jitless (`src/zod-config.ts`, imported first in `main.tsx`); no `sonner`; CodeMirror only inside an open shadow root, where it uses adopted stylesheets.
- A dependency that injects `<style>` breaks `e2e/csp.spec.ts`: configure it, never weaken the policy.

## Untrusted content

- Artifact files and Markdown are untrusted: `react-markdown` with `rehype-sanitize` and never `rehype-raw`, text as `<pre>`, binaries only as download links. The UI never frames or navigates to a file URL.
- Untrusted text goes through `VisibleText`, which shows hidden characters as code points.

## Secrets

- Tokens and secrets are never kept in the query cache or shown after their dialog closes; secret fields are write-only.
- A mutation keeps its variables: one that is called with a secret has `gcTime: 0`, and its caller resets it after the answer, also after a refusal.
- A mutation made offline waits and is sent by itself when the connection is back. One that makes a token or decides about an agent has `networkMode: 'always'`, so that it fails at once instead.
- A sign-in link's code is stripped from the URL at once and sent only after a click.
- An OAuth consent's request id is in that page's own query and in JSON bodies, never in an API path.

## Artifacts

- Rights come from the server's folder answers (`canPublish`, `canReview`), not from the role. Every refusal's text is shown, never swallowed.
- The artifact list is paged: `useArtifactPages` shows a page at a time; only `useAllActiveArtifacts` may be treated as the whole list.
- Approving needs the diff on screen and sends the version id it shows; rejecting does not need the diff. The content of pending files is not readable over REST.
- Every artifact mutation ends in `invalidateArtifacts`.
- A move or a change of rules sends the revisions of what is on the screen, never newer ones: those would vouch for what nobody read. Who sees the skill is read again after the revisions are.
- Without `audience` in a folder's answer show nothing about who sees it: the server left it out on purpose.
- What agents get is told by the skill set and the choices together: they are read and written as a pair (`skillset/useMySkill.ts`), or a row shows a reason that is no longer true. A chip field's Escape goes through `lib/keptOnEscape.ts`: Base UI clears every chip on it.
- Drafts live in `sessionStorage`, tagged with the user, and are cleared at sign-out. The create page uses a key no slug can produce.
- `subagents/subagentMd.ts` and `editor/paths.ts` copy the server's parsing rules: change them together.

## Editions

`@edition` resolves to `src/edition/core.ts` or, with `VITE_EDITION=ee`, `src/ee/index.ts`. Nothing outside `src/ee` imports it, and the alias is set in three places (`vite.config.ts`, `tsconfig.json`, `.dependency-cruiser.resolve.cjs`). Files under `src/ee` carry the licence header. `scripts/check-edition-dist.mjs` proves that the core bundle holds none of them.

Architecture rules are in `.dependency-cruiser.cjs`, each with a failing fixture in `test/architecture/fixtures`.
