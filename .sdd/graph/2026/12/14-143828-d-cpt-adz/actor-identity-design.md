# Actor identity: design record

Attached to the directive. It holds what the directive's body does not state: what capture writes and says per lookup result, worked scenarios, every existing identity check with what happens to it, and the rejected alternatives. Terms and failure-mode numbers are the directive's; "pin" is its actor pin. Code references point to main at `c125eafd`.

## What capture writes and says

For every name in an actor field, by lookup result:

| Result | Written | Capture says |
| --- | --- | --- |
| resolves | the actor's current canonical, plus the pin | playback shows a rewrite ("Christopher Hlubek → Christopher") |
| ambiguous | the name as given, no pin | a finding names the candidates; the agent may ask back |
| undeclared | the name as given, no pin | a finding; the agent may ask back |
| resolves to a retired actor, in an assignment (role, focus, involvement) | canonical plus pin | a finding ("Jonas is retired, assign anyway?") |

Examples (`actor_ids` is one map from name to actor entry ID and serves every actor field of the entry):

```yaml
# decision from a meeting; Benno has no actor entry yet
participants: [Christopher, Benno]
actor_ids:
  Christopher: 20260424-102742-s-prc-hav
```

```yaml
# role: who holds the part, and who stands behind the grant
kind: role
actor: Benno
participants: [Christopher, Benno]
refs:
  - id: <Benno's actor entry>   # added by capture; the role's pin
```

## Scenarios

**Renaming an actor.** The actor entry "Christopher" (alias "Christopher Hlubek") is superseded by one with canonical "Christopher Hlubek", under session participant "Christopher Hlubek". The name resolves to the current head and is written as "Christopher" with its pin. The renaming entry is never blocked. From then on "Christopher Hlubek" resolves as the canonical of an active head and "Christopher" as the canonical of a superseded actor entry. Pinned entries follow the lineage, and the session setting can stay as it is.

**A changed session name.** The session name is "Christopher Hlubek", a declared alias. Every capture writes "Christopher" with the pin, and nobody has to override anything.

**A name before its actor.** Entries name "Benno", and later "Benno Weinzierl", with no actor entry. Both stay unpinned and graph health shows one line per name. Once an actor entry declares "Benno" with alias "Benno Weinzierl", both names resolve and the lines disappear. Before this decision, the alias kept warning.

**A newcomer with a retired actor's name.** Benno A retired. Benno B joins, and the actor entry with canonical "Benno" raises the finding "same actor?". The answer is no, so it is written. "Benno" now resolves to B, the active head. Entries pinned to A stay with A; unpinned ones move to B (failure mode 2).

**Duplicates from concurrent branches.** Two branches each record an actor entry "Jonas" for the same person. After the merge, "Jonas" is ambiguous, new entries are written unpinned, and graph health shows it at session start. One entry superseding both heads merges the actors. It is captured even though its own participant "Jonas" is ambiguous at that moment.

**A shared alias.** Two active actors carry "Chris". A capture naming "Chris" gets a finding with both candidates, and the agent asks. Unanswered, "Chris" is written unpinned.

**Retirement and return.** A directive closes the head, and the actor's roles close by derivation. A return supersedes the closed head: the lineage continues and the roles closed by the retirement reopen. A role that was withdrawn earlier can be granted again by a new role entry that supersedes it.

**An actor in a shared graph.** The actor entry lives in a dependency graph and the role lives in the project graph. The lookup finds the actor through the dependency closure, and the pin and the role's ref use `<repo-id>:<entry-id>`.

**A person who moved to a shared graph.** The project closes its actor entry for Benno, and a dependency declares Benno as an active actor. "Benno" resolves to the dependency's actor, because status ranks above distance. Entries with a pin stay with the project's actor; entries without one move to the dependency's actor (failure mode 2).

**The same name in the project and in a dependency.** Both have an active "Chris". The project's actor wins, and graph health lists the hidden one. If both are the same person, they stay two actors (failure mode 4).

## Every identity check and what happens to it

| Check | Where | Today | New |
| --- | --- | --- | --- |
| `participantsCanonical` | gate, `internal/engine/predicates.go:283` | refuses an alias of an active actor | lookup, canonical plus pin, findings only |
| `roleActorResolves` | gate, `predicates.go:294` | any canonical a lineage ever carried | lookup, pin as ref, findings only |
| `aliasesWellFormed` | gate, `predicates.go:304` | own-actor hygiene, untrimmed | trimmed, case ignored |
| focus actors | none at the gate | — | lookup, pin, findings only |
| the refusals | lint only | type match only | gate refuses, lint warns on older entries |
| `participant-drift` | pre-flight, `internal/finders/preflight_mechanical.go:331` | high on an alias | removed |
| `focus-actor-drift` | pre-flight, `:368` | exact active canonical, high | removed |
| `actor-canonical-reused` | pre-flight, `:411` | canonical unique forever, high | removed; finding "same actor?" |
| `role-canonical-mismatch` | pre-flight, `:456` | current canonical required, high | removed |
| `role-refs-missing-head` | pre-flight, `:472` | ref to the head required, high | removed; capture adds the ref |
| `supersede-non-head` | pre-flight, `:313` | supersede targets a head | kept |
| actor rubric | `internal/llmops/preflight_templates/actor_capture.tmpl` | prose names "the string used in participants fields" | prose introduces the actor |
| role rubric | `role_capture.tmpl` | header names the head-ref check | follows the new checks |
| `validateParticipantCoverage` | lint, `internal/model/graph.go:963` | canonicals only, one warning per entry | pin, then lookup; one line per undeclared name |
| `validateAliasAmbiguity` | lint, `graph.go:997` | alias against alias | replaced by duplicate active canonicals |
| `validateActorInvariant` | lint, `graph.go:891` | canonical in two lineages ever | active actors only |
| `validateRoleOrphans` | lint, `graph.go:928` | role actor in no lineage | pin, then lookup |
| `validateSupersedes`, `validateCloses` | lint, `graph.go:1193`, `:1145` | type only | the refusals |
| capture guidance | `internal/baseprocedures/entries/20260703-094500-d-prc-cap.md:30-42, 193-220` | canonicals only, aliases "never a second canonical" | the lookup and pins |
| actor authoring fact (20260818-110000-s-prc-act) | internal/basefacts/templates/actor.md | a canonical never names a second identity; work is attributed by the canonical alone | follows the lookup and the actor pin |
| served actor list | `pkg/application/application.go:473` | active canonicals and aliases | plus undeclared names in use |
| session default | `pkg/application/capture.go:246`, `:148` | written as given, asked from the host again at write | resolved once, before the gate |
| views | entry filter `internal/model/graph.go:370`, `internal/finders/aggregation.go:72` | exact string | by actor |

## Alternatives rejected

- **Refusing aliases and serving canonicals to the drafting agent** (20261106-174926-d-cpt-kx0). This left the session name, renames and graph health unresolved, and the friction stayed.
- **Actor entry IDs instead of names**, also rejected in 20260423-150848-d-cpt-979. That would need the actor before any attribution and makes raw files unreadable. Names stay, and pins are added beside them.
- **Resolving only on read, with no pins.** An entry's meaning would drift with every later name change.
- **Canonicals unique forever.** That bars a newcomer from a retired actor's name for no gain.
- **Refusing ambiguous or undeclared names.** That blocks captures in states the graph can legitimately reach, including the capture that would repair them.
- **Letting the later declaration win on a shared alias.** That silently moves older entries to the newcomer.
- **Seeding an actor supersede from its head and listing consequences in playback.** No seeding machinery exists for any kind. With lineage and lookup, a rename, alias change or departure leaves every name resolving, so there is nothing to warn about.
- **Handing a role over by superseding it with another actor's role.** A role is one actor's grant.
- **Tying the git commit author to the participant.** That adds friction for no gain.
- **An "away" state on actors.** Closing the head means the actor left; temporary absence belongs in roles and focus.
- **Searching the project's graph completely before any dependency.** A retired actor in the project would win over an active one in a dependency, against the rule inside one graph, and closing a duplicate in the project would repair nothing.
