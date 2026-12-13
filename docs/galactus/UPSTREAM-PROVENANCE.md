# Upstream provenance

Snapshot reviewed on 2026-11-28. Exact repository pins:

| Repository | Commit | Repository-level license | Role |
|---|---|---|---|
| cbk914/ARTEX-Galactus | `10fb8d389d4bc977874f81527dc80bc491ad89e1` (main) | AGPL-3.0 | Authoritative fork main |
| BaaRai/ARTEX | `537a79941f1e4dbf35ebc1622ead2305861d269b` | AGPL-3.0 | Original upstream |
| wpsec/ARTEX-Pro | `2b4fe8f7865d6fc7f50c1965023c5ee534000ab8` | AGPL-3.0 | Selective reporting reference |
| MoLeft/ARTEX | `74e5e2c04542837695ade75491593d55bb8c49c8` | AGPL-3.0 | Browser/session reference |
| PraneshASP/foundry-mcp-server | `3627242fa6c4dfff65322224bf6cdd29f42a92aa` | MIT | Optional local-lab reference |
| brasalabs6/artex-mcp | `beb8aa09fb710a780fb474fc45a7701dee1fbb9a` | MIT | Read-only bridge reference |
| Credshields/solidityscan-mcp-server | `0f83c3a4145f00ba042615184f596620a4740987` | MIT | External-provider reference |
| trailofbits/slither-mcp | `17755731bf7aba6e5ed4d72e116d9d394430b1e2` | AGPL-3.0 | Local static-analysis reference |
| microsoft/playwright-mcp | `2337aff0213d28db41d3e3daf48cee19b3d0bd82` | Apache-2.0 | Existing integration reference |

These classifications were checked against root LICENSE files at the pins (Credshields uses LICENSE.md). They do not establish per-file or transitive dependency obligations. ARTEX-Pro's web/LICENSE is MIT but its scope is undetermined. Its NOTICE.md and THIRD_PARTY_NOTICES.md need component-level review before code import.

The local integration branch starts from `4db123ff36aa0325b05fd333c98f74d892db5f93`. No files from these reference repositories have been copied into it.

## Additional local reference checkout

The existing `X:\Github\ARTEX-Pro` checkout is clean at `db0f6261e1b0d78e8c0876c3b84c8adcc1c3aa2b` (2026-11-26). The earlier comparison pin `2b4fe8f7865d6fc7f50c1965023c5ee534000ab8` is not present in that checkout, so their ancestry and feature delta were not verified here. This is a second exact local snapshot, not proof of the current GitHub head. Its `server/delivery_report.go`, `db/finding_delivery_reports.go` and `web/src/lib/cvss-v4.ts` exist; the ARTEX-Galactus integration tree has no equivalent delivery-report route or deterministic CVSS v4 scorer confirmed by the targeted path and symbol search. No source was imported.

## Pins on 2026-12-10

> Update (2026-12-13): the four upstream commits named below are merged into `main` (`ff8effd8`).
> The text that follows describes the state on 2026-12-10. `v0.8.0-galactus.1` still lacks them.

| Repository | Commit | Role |
|---|---|---|
| cbk914/ARTEX-Galactus | `07b9d533f7d0c66543c1bb7b0c02ade2c6372829` (`main`, two commits after the tag `v0.8.0-galactus.1`) | Authoritative fork main |
| BaaRai/ARTEX | `5967e8f0` (`main`, 2026-12-09) | Original upstream |

The snapshot above (2026-11-28) is kept for the reference checkouts; this section supersedes the
two ARTEX rows with the pins that produced the deployed and staged artifacts.

Divergence at these pins: the fork is 276 commits ahead and 4 behind. The four upstream commits
missing from the fork are `da27c31e`, `741bf6f6`, `49eada36` and `5967e8f0`; they are listed
with their effect in `docs/security/REMEDIATION-STATE.md`.

Artifact pins for the revision installed in the isolated lab on Shadow Galactus:

| Artifact | SHA-256 |
|---|---|
| `artex-0.8.0-galactus.1-linux-amd64.zip` (matches the published `SHA256SUMS`) | `068ad6c1e2216cb08f80d1770ddf563115d24d171cfb20ecd02d3519ef8a0c2f` |
| `artex` extracted from that archive (56,393,854 bytes) | `6b47d092fba3381e41eaac7c5f5069a384e13f720f0c7df20e845bb691433d70` |

No commit in the fork or in the upstream range carries a GPG signature (`%G?` = `N`), so a
detached signature cannot be verified. The release workflow publishes a Sigstore attestation and
a CycloneDX SBOM, and those, the tag and the published `SHA256SUMS` are the provenance chain
available.
