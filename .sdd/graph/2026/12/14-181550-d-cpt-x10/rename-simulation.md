# Simulation record: renaming a `repo_id` through `previous_repo_ids`

Run on 2026-12-14 against a spike on `main` at `d2a64669` (13 files, 243 added lines, kept on the local branch `spike/repo-id-claims`). The spike is evidence for the design, not the implementation: it uses a process-wide alias table and shells out to `git`, which the real change must not.

## Setup

- An isolated home directory (`HOME` and the three XDG roots), so no real state was read or written.
- Two fake Git hosts, mapped with `url.<path>.insteadOf` so clone URLs derive `oldhost.test/...` and `newhost.test/...`.
- Repository R, renamed from `oldhost.test/org/r` (old id) to `newhost.test/org/r` (new id) with `previous_repo_ids: [oldhost.test/org/r]`.
- Dependents D, D2, F and G. D holds a ref written with the old id.
- Real `sdd serve` processes driven over stdio, several at once, plus CLI commands.
- The released binary 0.18.0-alpha.3 for the old-binary cases.
- A local Ollama embedder (`qwen3-embedding:8b`) for the index cases.

## What the spike changes

| Area | Change |
|---|---|
| Config | `previous_repo_ids` on the per-repo config |
| Session and staged-file stores | the store of each claimed id is a further location after the current one; a log there keeps its recorded id on disk and is reported under the current id |
| Checkout check | a checkout is the server's repository when the ids are equal or either side claims the other's |
| Registry lookup | a declared id with no connection of its own resolves to the connection whose cached config declares or claims it |
| `sdd repo add` | a repository that claims a connected id repoints that connection; no second dependency is declared when the dependent already declares a claimed id |
| Ref prefix and member lookup | every id of a reached repository other than the one the graph declares maps to the declared one, built once from the cached configs of the dependency closure |
| Index | when the current id has no store and a claimed id has one, it is copied to a sibling and renamed into place |

## Results

### The renamed repository

| Scenario | Unchanged `main` | Spike |
|---|---|---|
| Server started before the rename, after the rename reaches its checkout: branch-bound read, staging a file, starting a capture, opening a session | branch-bound read fails ("acquiring that branch failed") | all work |
| Server started after the rename resumes a session created before it | `unknown session` | resumes, staged files readable |
| Both servers use that session in turns | not possible | works; all 19 metadata lines of the log keep the old id |
| Server started after the rename resumes a session an old server created after the rename | `unknown session` | resumes |
| Server started before the rename resumes a session created under the new id | `unknown session` | `unknown session` until restarted |
| Worktree on a commit from before the rename (config says the old id) | its sessions are invisible to other servers | starts, and both directions resume each other's sessions |
| Released binary 0.18.0-alpha.3 after the rename | warns `ignoring unknown config key`, starts under the new id, old sessions `unknown session` | same |
| Released binary, `.sdd/meta.json` raised to `minimum_version: 0.19.0` | `sdd serve` refuses: "binary version 0.18.0-alpha.3 is below the graph's minimum_version 0.19.0; upgrade sdd to continue". CLI `show` still reads. | same |
| Index after the rename | 31 entries embedded again, 42 s | 0 embedded, 31 skipped, 25 ms; vector search through a server complete at 31 of 31 |

### Dependents

| Scenario | Unchanged `main` | Spike |
|---|---|---|
| Dependent does nothing, cache pulls the rename | works | works |
| Old host deleted | sync fails, cached copy still read | same |
| `sdd repo add` with the new clone URL | second clone, second registry entry, both ids declared and committed | same connection repointed, declaration unchanged, sync works again |
| Entry in a dependent that declares the old id, ref written with the new id | unresolved, lint warns "not a declared dependency" | resolves |
| Dependent edits its config to declare the new id; older ref written with the old id | unresolved | resolves, shown under the new id; lint reports nothing; no file changed by sdd |
| Server started before the dependency's rename reached the cache, ref written with the new id | not found | not found until restarted |
| Fresh machine, dependent still declares the old id, old host gone | cannot connect | init hint names the old host; `repo add` with the new URL connects; old refs resolve |
| Fresh machine, dependent declares the new id | — | init hint names the new host; old refs resolve |
| G depends on D2 (declares the old id) and F (declares the new id) | the renamed repository loads twice | loads once; refs from both resolve to the same entry; one hit in a search over all repositories |

### Tests

`go test` passes on the spike for `pkg/...`, `internal/model`, `internal/finders`, `internal/handlers`, `internal/cliapp`, `internal/repos` and `internal/proctest`.

## Not simulated

- The hosted composition, which is not in this repository.
- Storing a newly captured ref under the declared id when it was typed with another id of the same repository. The spike resolves such a ref and stores it as typed.
- Two repositories claiming the same id, and a current id colliding with a claim.
- Which id a read displays when a repository is reached under two ids through different dependents. The spike shows the one reached first.
- Captures through the full procedure, which need an LLM.

## Earlier code reading that the simulation replaced

Two read-only code checks preceded the spike. Their findings that held:

- About 30 places identify a repository by the id string as written; translating at each is not viable. The ref-prefix parser has 13 callers and the member lookup is the shared path behind them.
- Four project-equality checks reject a session recorded under another id.
- `sdd serve` freezes its identity, dependencies, store locations and member runtimes at start and never pulls a dependency cache.
- A dependency's index store is keyed by the id the connection is registered under.
