# scim (SCIM 2.0 provisioning)

Speaks SCIM and keeps the provider's records; the rules about people, groups, the last admin and what the provider owns are in the core (`internal/modules/identity/CLAUDE.md`, "Directory calls").

- **Its own small connection pool.** A group write holds an `ee_scim` transaction while identity works on the core's pool. Whoever holds a SCIM connection may wait for a core one; a holder of a core connection must never wait on a SCIM lock. Breaking this deadlocks.
- With `SCIM=on` and the licence, directory mode is switched on at the start and stays on until a restart, even if the licence lapses; requests are then refused with 403.
- Identity's guarded write goes first, then the SCIM record. Members' rows are locked in user-id order before groups are recomputed and sent as one batch, which commits detached from the request.
- A SCIM record whose person is no longer linked is treated as absent and deleted on sight, so a later POST links the person again.
- `DELETE` deactivates the person and keeps the record.
- PATCH accepts the dialects of Entra ID and Okta (operation names in any case, booleans as strings, no path with a value object). Their recorded sequences are integration tests: add a new provider's the same way.
- The bearer may come without the `Bearer` scheme, since Okta's header mode sends the field as typed. The token check runs before the licence check, so an anonymous caller learns nothing.
- `local:` group names are refused, `ar:` only when a write brings one in: a Group stored with it before still takes member changes (a removal must never be blocked), and its `ar:` name is left out of its members' sets.
