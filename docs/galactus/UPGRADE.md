# Upgrade and migration-lineage note

Status: source reconciliation only. No operational database upgrade has been performed.

The reconciled migration chain uses the fork's chat-bridge migration at 0015, upstream migrations through 0026, session revocations at 0027, campaign network rules at 0028, direct-IP intent at 0029, the intercept summary at 0030, local gateway denial and RLS migrations at 0031 and 0032, and the official proxy-pool and user-store migrations appended as 0033 and 0034. The later upstream migrations follow in order: coverage mode at 0035, task Turbo mode at 0036, and dreamer candidates, the coverage asset index, dreamer background and dreamer controls at 0037 to 0040 (upstream 0030 to 0035). The upstream migrations of 0.7.2 and later follow: LLM profile extra body, Android frontier prerequisites, app scope kind and the JEPA world model at 0041 to 0044 (upstream 0036 to 0039), then conversation Turbo mode and omitted coverage candidates at 0045 and 0046 (upstream 0040 and 0041). SQL bytes for the renumbered files are unchanged. The two official migrations originally numbered 0028 and 0029 conflict with this fork's existing versions; a database that has already applied those official versions needs lineage-specific conversion before it can use this branch.

The old `artex-lineage-convert` utility assumed chat bridges were migration 0018 and security migrations occupied 0015-0017. Those assumptions no longer hold, so the utility was removed. Do not run an older copy against this branch.

`db.Open` checks recorded migration names and checksums and refuses a database from a conflicting lineage before applying pending migrations. An operational upgrade requires a verified backup, a restored rehearsal database, an inspection of `schema_migrations`, and a lineage-specific conversion reviewed against the actual deployed state. Do not edit `schema_migrations` manually or promote this source merge to production based on a fresh-database test alone.

The read-only operational check on 2026-11-28 found schema version 14. This historical observation does not establish the current operational state.
