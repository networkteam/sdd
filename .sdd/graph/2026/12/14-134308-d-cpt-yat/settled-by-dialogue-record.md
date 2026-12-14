# A directive holds after its work is done: dialogue record

Record of the dialogue between Christopher and Claude, 2026-11-12 to 2026-11-14, as far as it concerns the status of decisions a done closes. The same dialogue also concluded that the `guiding` intent is phased out into rules; that part is recorded separately.

## Starting point

Christopher's position: a settled directive, or a pending directive whose work is fulfilled, should keep holding and stay findable. He asked whether the graph already works that way. It does not.

Findings from the code and the shipped facts at the time of the dialogue:

- A directive closed by a done and a directive closed by another directive both derive the status `closed-by`. Only the closer's kind tells them apart, and no view shows it.
- The type-system overview fact says "any entry that states why another no longer holds may close it". Under that wording a done that delivers a directive declares it no longer in force.
- The `active` view filter excludes closed and settled entries, so both leave catch-up, focus and the session-opening lanes.
- Search demotes closed entries. Two multipliers exist: 0.85 in `internal/finders/search.go` and 0.5 in `pkg/application/vector_search.go`. Which surface uses which was not traced.
- The directive fact's test for `settled` intent, "was the deciding the whole of it", with "why nothing follows", reads as binding nothing afterwards.

Consequence observed: an agent that wants a decision to stay in force has one intent that says so, `guiding`. Christopher reports six runs of a capture evaluation (three models) that recorded a scoped working approach as a guiding directive, and he corrects the same choice in sessions. A read of the active guiding directives in three other graphs found the same cause: in two of them, guiding was chosen for decisions already built, because any other intent would have removed them from the active view.

## Status table

| What happened | Edge | Status before | Status decided | Holds |
|---|---|---|---|---|
| Work is owed | none, intent `pending` | `active` | `active` | yes |
| Settled at capture | none, intent `settled` | `settled` | `settled` | yes |
| Work delivered | a done closes it | `closed-by` | `settled-by <done>` | yes |
| Retired | a directive closes it | `closed-by` | `closed-by <directive>` | no |
| Replaced | a directive supersedes it | `superseded-by` | `superseded-by` | no, the successor does |

Rules that make the table hold:

- Closing by a directive wins over settling by a done. A directive delivered and later overruled has both closers and reads `closed-by`. The derivation at the time took the first closer it found.
- A done never retires. A done whose body says the work was dropped or done another way is the wrong entry: abandonment is a closing directive with the reason, a changed approach is a superseding directive.
- A directive may close any settled directive, born settled or settled by a done. A done may not close a settled directive.
- Signals keep `closed-by`. A gap a done resolved is over and holds nothing.
- Intent and status are two things. Intent is stored and says what the directive obliged at capture; status is derived and says where it stands. A delivered directive stores `pending` and shows `settled-by`.

## Why `settled-by`

Alternatives weighed, in the order they came up:

1. **New vocabulary** ("in force, delivered, retired, superseded"). Rejected by Christopher: the graph already has `pending`, `settled`, `active`, `closed-by`, `superseded-by`, and only one split is missing.
2. **`done-by` or `delivered-by`** as the one new label. Dropped in favour of the next.
3. **`settled-by`**, Christopher's proposal. The directive that introduced intent created `settled` for decisions complete on arrival and rejected the alternative of pairing each with a done. A pending directive closed by a later done reaches the same end state by the long route. The same entry wanted born-settled and closed-by-later-work to stay distinguishable; `settled` and `settled-by <id>` keep that.
4. **A separate `retires` edge** for a closing directive, so the stored field differs. Not taken: agents working through the engine fill a described field and never see the stored name, and the status carries the distinction. The cost would have been one more lifecycle edge in model, validation, presenters and docs.
5. **An explicit marker on the closing edge** instead of deriving from the closer's kind. Not taken: it adds a field to every close and leaves all existing closes unmarked.

Known weakness of deriving from the closer's kind: it rests on the convention that a done closing a decision means delivery. Old dones that closed a directive for another reason read as settled until grooming finds them.

## Label for every decision, binding for directives

The challenge was whether `settled-by` should apply to plans, activities and focus entries, which a done also closes.

- **Plan.** A delivered plan's acceptance criteria describe what was built then. Later work changes those details without superseding the plan, so delivered plans drift from the current state. Treating them as binding would produce false contradictions on most design changes. Worked case: the plan that built the intent attribute has an acceptance criterion about the pending and guiding split in catch-up; phasing out guiding should not require superseding that plan.
- **Activity.** Finished once done. Nothing in it can hold.
- **Focus.** Says what has priority now. Once its finish line is reached it is over.

Restricting the label to directives would have moved the ambiguity one kind over: a built plan and a dropped plan would both read `closed-by`.

Decided: the label applies to every decision a done closes. What it obliges is stated per kind. A settled directive holds; a settled plan is a record of what was accepted; a settled activity or focus is finished. Binding belongs to directives, and to rules once they exist.

Christopher's reading of the same point as a test between the kinds: a directive holds after it is fulfilled; a plan cares only about its acceptance, and later directives and plans can change that result without touching the completed plan.

## Surfaces affected

Listed in the dialogue as what a full delivery touches. Only the first three groups are committed by the entry; the rest was laid out and deliberately not designed.

**Committed**

- Model: derived status gains `settled-by`; closing directive wins; a directive may close a settled directive; a done may not. Not verified in the dialogue: whether an already closed directive can be closed or superseded again without a warning. That path is how overruling happens.
- Rendering: entry lines and `show` print the new status.
- Base facts: the overview's retirement sentence; the directive fact's retirement paragraph and its `settled` test ("no work follows"); the done fact (closing a commitment settles it, and when a done must not close); the kind-choice fact (its commitment test sorts by how the commitment ends); per-kind statements of what settled means.

**Laid out, not designed** (Christopher: needs concrete user stories first)

- Search: full weight for settled directives; whether other settled decisions keep a demotion.
- Views: a filter for directives that hold (active, settled, settled-by); documented in the view reference fact.
- Procedures: one orientation sentence that settled directives hold; capture playback naming what a closing edge does for the entry being drafted (a done settles, a directive retires); engage and implementation briefs listing the directives that hold for the topic; a groom sweep for settled directives that later entries contradict without closing them.
- Checks: a done closing a decision must show delivery, and a body that reads as abandonment points to a directive; a draft that contradicts a settled directive must supersede or close it, which requires the graph-fit check to see settled entries; the settled justification reworded to "why no work follows".
- Docs and UI: the entry-kinds reference, the browsing guide, the German vocabulary, any UI status display. Requirement from Christopher: the meaning of a directive closing a directive must be understandable from what ships, for agents, in the docs and in the UI.

## The model applied to itself

The directive that defined the intents was closed by a done. Under this decision it is settled and holds. Phasing out guiding overrules part of it, so that decision has to supersede it explicitly. The plan that built the intents needs nothing. This is the directive and plan difference in one real case.
