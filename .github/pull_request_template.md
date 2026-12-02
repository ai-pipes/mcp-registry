## What and why

<!-- What does this change, and why is it needed? Link the issue if there is one. -->

## How it was tested

<!-- Tests added or changed; manual checks (smoke, e2e) if relevant. -->

## Checklist

- [ ] `make go-verify` and `pnpm verify` are green locally (and the suites the change touches: `make compat`, `make e2e-flows`, the smoke scripts).
- [ ] New behaviour is covered by tests written first; bug fixes include a regression test.
- [ ] No architecture, lint, coverage or CSP rule was weakened.
- [ ] No secrets, tokens or call payloads are logged or returned to clients.
- [ ] `CLAUDE.md`, `README.md` and `.env.example` are updated if behaviour, configuration or vocabulary changed.
- [ ] Commit messages follow Conventional Commits.
- [ ] I have signed the [Contributor License Agreement](https://github.com/ai-pipes/mcp-registry/blob/main/CLA.md) (CLA Assistant asks on your first pull request).
