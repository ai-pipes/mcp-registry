# Compatibility suite

Black-box scenarios that judge an IMAGE against the **reference**: a published release, now 2.4.0, pinned by digest. How to run it, its variables, area patterns and goldens: `CONTRIBUTING.md`, "The compatibility suite".

## Rules

- **A scenario or golden changes only together with confirmation against the reference image**, never to make the server pass. A new subtest is first proven on the reference (`make compat-reference-run`); so is a mechanical change such as a wait bound.
- **Decided deviations.** Where this tree must differ from the reference (an owner decision), add a `harness.Deviation`, an entry in `AllDeviations` (`harness/deviations.go`, the list and the source of truth) and two branches in the scenario: `if s.Fixed(harness.DevX) { decided } else { reference }`. Never weaken the reference branch. Prove the decided one: a `COMPAT_FIXED=all` run against the reference must fail exactly at the deviation sites, each for its own reason.
- A new core migration extends the deviation about migrations: the reference then refuses the database.
- When a new release becomes the reference, its deviations leave the registry and their scenarios keep only the decided branch. Every pin of the reference must stay equal (a test checks).
- Goldens are recorded only from the reference; a decided behaviour has none and asserts the stated texts instead.
- **Vectors and rankings are never committed:** they differ between CPUs of one architecture by up to 0.015. They are compared at test time with a second stack of the reference image on the same machine.
- Where editions differ, use `harness.EE()`; `COMPAT_EDITION` must match the edition the image starts as.
- The harness never pulls images.
- Do not add fields to the shared `catalogView`: it is compared between versions. Give a new field a view of its own.
- A new Docker-free test is added by name to the `Makefile`'s `go-verify` line and may not boot a stack.
- A property a broken server could plausibly lose deserves a distortion in `selfcheck/`. A distortion no scenario catches is a gap in the suite: fix the suite, not the self-check.

## Learned the hard way

- The harness drops idle connections after 1 s: a POST on a connection the app is just closing fails with an EOF nobody retries.
- Do not assert `/healthz` right after a start; use `Stack.Answers`. A loaded host can stall a fresh app. Probes have scenarios of their own.
- Waits are upper bounds, not expectations: delivery of a whole catalog may take a minute on a loaded host.
- A swapped image was killed, so its leader lease is still live: poll for first-start records and at-start jobs, and plant a marker before asserting that something did not happen.
- Stacks run without the cap on concurrent calls; only its own scenario sets one.
- `Server` and `X-Powered-By` headers must be absent; that is a deliberate requirement.
- The fakes are on Docker's private network, so `UPSTREAM_DENY_PRIVATE` cannot be judged here.
- Time travel is done with SQL and assumes the schema of the image under test.

## Schemas

`schemas/` is exported from `packages/contracts` by `make compat-schemas`; CI fails when it is stale. `internal/platform/httpx/schematest` implements only the JSON Schema keywords these files use and refuses others.

## Browser flows (`e2e/` here, specs in `/e2e/flows`)

- `make e2e-flows` runs the real UI against the real image. The rule about the reference does not cover them: they judge only the image of this tree and change together with the page. Specs take texts from `apps/web/src/strings.ts` and locate by role.
- The control API knows fixed, typed operations only: no free-form SQL or CLI arguments.
- Every spec runs under the guard (`e2e/flows/guard.ts`), which creates the pages and scans every response for secrets. Register a new secret with `guard.secret`; never create a page behind it. The menu asks the server on every page, and a new document drops an answer that is still being read: leave a page only through `openDocument`, `reloadDocument`, `backDocument` or `leave`. `00-guard-selftest` covers its transitions.
- Overview counts the servers and calls of the whole stack. A spec that asserts its numbers uses the `oidc` stack and turns its broken server off at the end; on `plain` other specs leave rows. Any other spec looks for its own row.
- The fake providers show a consent page on purpose: an immediate redirect hides the `SameSite=Strict` difference between the same-site and cross-site connect flows.
