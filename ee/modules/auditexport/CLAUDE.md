# auditexport (hash chain, sinks, retention rules)

Seals the records of `platform.audit_log` into a chain in `ee_auditexport.*` and exports them. It only reads the audit log, never alters it.

## The chain

- Records are sealed after the fact by a job, in the order given, not strictly by id: a transaction may commit after one with a higher id. A daily catch-up finds what the sealing window missed.
- With `AUDIT_CHAIN_KEY` every hash and every table of the chain (rows, segments, anchor, head, prunings) carries a MAC. A **segment** starts at the first record and whenever the key changes. Without a key records are only numbered.
- The encodings in `domain` are versioned and pinned by fixtures: a different byte makes every existing chain fail verification.
- **The jobs vouch only for what a key they hold verifies.** If the head does not verify, sealing stops, retention deletes nothing, and one error is logged; it must never start a fresh segment over a damaged chain.
- Retention may delete only sealed records that every configured sink has sent (`HoldBound`). Each deleting run is recorded with a MAC, which is what later excuses the missing records. This recording goes on without a licence too, or a chain would show unexplained gaps.
- An expired paid licence stops the sinks, not the sealer or the hold: a sink that is stopped still holds its records back. Do not lift the hold there; the records would be gone before the renewal sends them.
- The anchor moves only over a contiguous, verified and excused range. Rows sealed without a key are never pruned.

## `verify-audit`

- Fails on any problem except unsealed records, and on any segment it could not verify: a missing key or an unkeyed segment never passes silently.
- **Known limit:** someone who can write the database can reset or consistently rewrite the chain. That is detectable only against an exported copy (`seq` and `hash` of each record). Say so in the documentation; do not claim more.
- Run during a retention run it may report `deleted` once; repeat it.

## Sinks

- At least once: the position moves only after a send succeeded. Each sink has its own job, position and back-off, so a hanging one holds back nothing else but retention.
- The record format, the webhook signature and the syslog framing are stable surface.
- Plain `http://` or `tcp://` may only reach private addresses, judged on the address actually dialled. TLS verification is never switched off; tests use a seam.
- **Syslog has no acknowledgement.** The sink keeps what it wrote until the connection has stayed open for a while and sends it again on a new one: twice rather than never. What a receiver had not read when it dropped the connection later, or what is unconfirmed when the process ends, can still be lost. The webhook has no such window.
- Failure labels only, never a receiver's answer or a TLS error text.
