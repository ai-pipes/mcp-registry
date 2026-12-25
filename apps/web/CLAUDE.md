# Web UI

React 19 SPA on Vite+, served by the Go server. UI kit: **shadcn/ui on Base UI; Radix is forbidden** (checked in the code and the lockfile). It talks to the server over HTTP only; shared types only through `@mcp/contracts`.

## Conventions

- `src/api` holds the typed client and the query hooks and imports no components. Responses are validated with the contract schemas.
- `src/components/ui` is generated: from `apps/web`, `pnpm dlx shadcn@4.23.0 add <name>` (`pnpm --filter ... dlx` does not work). Edit a generated file only with a `// changed: <why>` comment. Base UI takes `render={<Link />}`, not `asChild`.
- Own components only where shadcn has none; Tailwind and `cn()`, colours only through theme variables, no CSS file but `src/styles/global.css`.
- All texts are English and live in `src/strings.ts` (the enterprise ones in `src/ee/strings.ts`). Success through `notify.success`; form errors under the field.
- **Adding a page:** the component in `src/<section>/XxxPage.tsx`, texts, data through `api` and TanStack Query, the route in `src/app/routes.tsx`, the menu item in `src/app/Layout.tsx`, a test with `renderWithApp` and msw (an unhandled request fails it), and the page in `e2e/csp.spec.ts`.
- Admin pages sit under `RequireAdmin`, and a member's page never calls an admin route.

## Screenshots

- `pnpm visual` compares `visual/` (its own Vite entry, never in a product build) with `e2e/visual/__screenshots__` in a pinned browser image; `pnpm visual:update` rewrites the pictures. A changed picture is reviewed like code: never update one to get green, never raise `threshold` or `maxDiffPixels` or add retries.
- A page is added in `visual/main.tsx` under its real path, without `Layout`. Any request the spec does not stub fails it.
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
- A sign-in link's code is stripped from the URL at once and sent only after a click.
- An OAuth consent's request id is in that page's own query and in JSON bodies, never in an API path.

## Artifacts

- Rights come from the server's folder answers (`canPublish`, `canReview`), not from the role. Every refusal's text is shown, never swallowed.
- The artifact list is paged: `useArtifactPages` shows a page at a time; only `useAllActiveArtifacts` may be treated as the whole list.
- Approving needs the diff on screen and sends the version id it shows; rejecting does not need the diff. The content of pending files is not readable over REST.
- Every artifact mutation ends in `invalidateArtifacts`.
- Without `audience` in a folder's answer show nothing about who sees it: the server left it out on purpose.
- Drafts live in `sessionStorage`, tagged with the user, and are cleared at sign-out. The create page uses a key no slug can produce.
- `subagents/subagentMd.ts` and `editor/paths.ts` copy the server's parsing rules: change them together.

## Editions

`@edition` resolves to `src/edition/core.ts` or, with `VITE_EDITION=ee`, `src/ee/index.ts`. Nothing outside `src/ee` imports it, and the alias is set in three places (`vite.config.ts`, `tsconfig.json`, `.dependency-cruiser.resolve.cjs`). Files under `src/ee` carry the licence header. `scripts/check-edition-dist.mjs` proves that the core bundle holds none of them.

Architecture rules are in `.dependency-cruiser.cjs`, each with a failing fixture in `test/architecture/fixtures`.
