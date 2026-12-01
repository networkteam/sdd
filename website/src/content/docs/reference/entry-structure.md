---
title: Entry structure
description: What each part of a graph entry means, from its ID and layer to its references, closes, supersedes and status.
---

Every entry in the graph has the same parts. `sdd show` prints them as a header above the entry text, and your agent shows the same fields when it plays an entry back to you before writing it. This page explains each part except the kind, which [Entry kinds](/sdd/reference/entry-kinds/) covers.

```yaml
---
id: 20261104-091530-d-tac-k2m
type: decision
kind: plan
layer: tactical
confidence: medium
participants:
    - Dana
topics:
    - shop/pre-orders
refs:
    - id: 20261103-170212-s-tac-8qa
      kind: addresses
      desc: the waiting-time gap this plan answers
status: active
time: "2026-11-04 09:15:30"
---
```

## ID and time

An ID reads as date and time, type, layer and a random suffix:

```text
20261104-091530-d-tac-k2m
```

- date and time: when the entry was written, here 4 November 2026 at 09:15:30
- type: `s` for a signal, `d` for a decision
- layer: `stg` strategic, `cpt` conceptual, `tac` tactical, `ops` operational, `prc` process
- suffix: three random letters or digits that keep IDs unique

The short form `d-tac-k2m` drops the date and time. sdd accepts it wherever it takes an ID, and your agent uses it in dialogue. When a short form matches more than one entry, sdd lists the candidates. An entry in a [connected repository](/sdd/guides/connected-repositories/) is named with that repository's ID in front, `<repo-id>:<entry-id>`.

The file of an entry follows from its ID: `.sdd/graph/2026/11/04-091530-d-tac-k2m.md`.

`time` repeats the date and time from the ID. It records when the entry was written, not when its observation was made or its decision taken. An entry recording last month's meeting carries today's time, and its text says when the meeting was.

## Type and kind

The type says whether the entry records something noticed (a signal) or something committed to (a decision). The kind says which question it answers. [Entry kinds](/sdd/reference/entry-kinds/) explains each kind.

## Layer

The layer names the depth of the thinking an entry holds.

| Layer | In the ID | Thinking | Example |
| --- | --- | --- | --- |
| strategic | `stg` | why, direction | We grow by serving regular customers better, not by opening a second location. |
| conceptual | `cpt` | approach, shape | Regulars order ahead online and collect at a separate pickup counter. |
| tactical | `tac` | structures, trade-offs | Pre-orders close at 8 pm the day before, trading late orders for one planned baking batch. |
| operational | `ops` | individual steps | Put up the pickup counter sign before Monday's opening. |
| process | `prc` | how we work | Both owners agree on a change to opening hours before it is announced. |

The layer names depth, not urgency or importance. It names where the thinking arrived, not where its inputs sit. An insight drawn from several operational deviations is strategic if that is where its reasoning landed. A question takes the layer of the unknown itself, not of the occasion that raised it: a doubt that came up in day-to-day handovers can open a conceptual question.

Some kinds have a fixed or a typical layer:

- Actors, roles and procedures are always process, because they describe how the project works, not the work.
- Most aspirations are strategic, because setting direction for the whole is strategic thinking.
- Most foci are tactical, because arranging current work is tactical. A focus at a higher layer reaches further and names its work less specifically.

## Confidence

`high`, `medium` or `low`: how well the entry is founded. Medium is reasonable but not yet validated; low is a hypothesis.

Confidence grades the evidence, not how firmly anyone holds the view. A fact needs strong evidence for `high`, not confident wording. Some kinds say what exactly the grade covers:

- [Gap](/sdd/reference/entry-kinds/#gap): both sides of the deviation. Low or medium says one side is uncertain, and the text names which.
- [Insight](/sdd/reference/entry-kinds/#insight): the evidence behind the connection. A lower grade says it needs more instances or a check, and the text names what would firm it up.
- [Aspiration](/sdd/reference/entry-kinds/#aspiration): how far the direction has proved itself. A new one may start low and rise as the work keeps aligning with it.
- [Role](/sdd/reference/entry-kinds/#role): may sit below high, because the part a person plays drifts as the project does.

## Participants

The people whose reasoning shaped the entry, and the people who acknowledged its consequences, for example by agreeing to a decision. When the entry is questioned later, the dialogue returns to them. Attending a meeting is not taking part. The agent that drafted the entry is never listed.

Each person appears under the canonical name from their [actor](/sdd/reference/entry-kinds/#actor) entry. Someone without an actor entry yet appears under the name they are known by, and sdd warns about that name until their actor entry is recorded. When nobody else took part, the entry lists you alone.

## Topics

Labels that group entries by subject, such as `shop/pre-orders`. A label is a path of parts joined by `/`; each part holds letters, digits and hyphens. sdd compares labels without regard to case. A topic filter includes the labels below it: `topic("shop")` in `sdd view` also lists entries labeled `shop/pre-orders`.

Labels work only when they are reused. Your agent proposes labels already in use, and a new label deliberately starts a new group. An [annotation](/sdd/reference/entry-kinds/#annotation) can add topics to the entries it points at; `sdd show` lists those with the entry's own.

## Summary

A language model writes the summary when the entry is recorded, in the graph's configured language. Its first sentence says what the entry observes, commits to or records; the rest says how it relates to the entries it links to directly. Your agent compares the summary with the entry and corrects it if it drifted.

Lists in `sdd view` and `sdd search` show the summary, and `brief` layouts its first sentence. `sdd show` prints the entry text instead; `--with-summary` adds the summary.

Unlike the rest of the entry, the summary can be regenerated or corrected after writing. It tells you whether an entry is worth reading and can miss a condition the text states. Read the entry before relying on it.

## References

`refs` lists the earlier entries this entry points at. Each reference has the target's ID, a kind that says why it points there, and an optional `desc` with the reason in this entry's own words. `sdd show` prints the `desc` under the reference, marked `↳`.

A reference never changes the target's status. Retiring or replacing an entry takes [closes or supersedes](#closes-and-supersedes).

**Direction.** A reference sits on the entry written second, because an entry can only point at entries that already exist. Most kinds point back at earlier context. Two kinds point forward, from an entry to work that follows from it: `surfaces` and `required-by`. One reference connects both ways: `sdd show` lists it upstream on the entry that carries it and downstream on its target, so no reference back is needed.

**Choosing a kind.** Your agent picks the kind from what the entry's text says, and you check it at playback. `related` is the last resort, used only when no other kind fits.

Every target must exist, or sdd refuses to write the entry. A target in a connected repository is written as `<repo-id>:<entry-id>`. Older entries may carry the kinds `grounds` or `evidence`; sdd reads both as `grounded-in`.

### grounded-in

The target is a basis this entry rests on: a standing directive or an aspiration it conforms to, a fact it takes as premise or cites as proof, an insight it reasons from. The kind of the target tells whether the basis is evidence or reasoning.

Choose `addresses` instead when this entry acts on the target rather than reasoning from it, and `builds-on` when it extends a closed line of work.

Example: a plan to bake pre-orders in one batch is grounded in a fact that the oven takes 40 minutes to heat up.

### builds-on

This entry continues a target that is closed, or takes the next step after finished work.

Choose `refines` instead when the target is still active and this entry sharpens it in place. Choose `addresses` when this entry carries out the target's commitment. Taking up a follow-up that a done flagged is `builds-on`.

Example: a plan for a second pickup counter builds on the done that records opening the first one.

### refines

This entry sharpens an active target in place: it narrows or clarifies the target's commitments without replacing it. The target and its refinements are completed together, by the entry that closes them all.

Choose `builds-on` instead when the target is closed. Choose `addresses` when this entry carries out the target rather than sharpening it.

Example: a directive that every pre-order needs a phone number refines the active pre-order plan.

### addresses

This entry acts on the target. It responds to a gap, a question or an insight, or it carries out a decision's commitment, possibly only part of it, without closing it.

Choose `grounded-in` instead when this entry only reasons from the target. Choose `required-by` when the target is waiting on this entry rather than being carried out by it. A done is never addressed: it records finished work, so nothing is left to act on. Point at a done with `builds-on`, `grounded-in` or `surfaced-by`.

Example: the pre-order plan addresses the gap that regular customers wait too long at the counter.

### surfaces and surfaced-by

The work of one entry raised the other: created it or discovered it. Which kind applies depends on which entry is written second.

- `surfaced-by` sits on the entry that was raised, pointing back at the entry whose work raised it.
- `surfaces` sits on the entry whose work raised the other, pointing forward at it, when the raised entry was written first.

Choose `grounded-in` instead when this entry only reasons from the target and would exist without its work. Choose `related` for plain neighboring context. `surfaced-by` matters most when the entry that raised this one is a done, where `addresses` does not apply.

Example: a gap about an unreliable oven thermostat, found while baking the first pre-order batch, is surfaced by the done that records that batch. If the gap was recorded first, the done carries `surfaces`, pointing at the gap.

### depends-on and required-by

One entry's work cannot proceed until another lands or holds. Which kind applies depends on which entry is written second.

- `depends-on` sits on the dependent entry, pointing at its prerequisite.
- `required-by` sits on the prerequisite, pointing forward at the plan, activity or focus that was waiting for it, when that entry was written first.

Choose `grounded-in` instead when the target is a basis to reason from, not something to wait for. Choose `addresses` when this entry does the target's work rather than enabling it.

Example: the pre-order plan depends on a directive that chooses the payment provider. If that directive is recorded after the plan, it carries `required-by`, pointing at the plan.

### related

A neighbor: a parallel sibling, or context that a decision has to take into account without acting on it. It applies only when no sharper kind fits, so check the others first, and never add it only to point back at an entry that already points here. For a decision as target: this entry carries the decision out, `addresses`; it only has to take the decision into account, `related`.

Example: a plan for home delivery is related to the pre-order plan running in the same month.

## Closes and supersedes

`closes` and `supersedes` list entries by ID, like references, but they change the status of the entries they name.

- `closes` retires the target: it is finished or no longer holds, and this entry says why. A done closes the work it completed. A directive closes a decision that will not be carried out. A fact or insight closes a question it answers. A gap can close an entry that its deviation shows no longer holds.
- `supersedes` replaces the target with this entry, which keeps the line from the old entry to its successor. The replacement has the same type as the target, signal for signal, decision for decision. It usually has the same kind; superseding a directive with a plan reclassifies it.

sdd refuses three closes, whatever the entry says:

- A question, an actor or an annotation closes nothing, because none of them states a finding.
- Only a directive may close another decision. A decision of another kind replaces a decision with `supersedes`.
- A settled directive cannot be closed, only superseded.

Every other close is allowed when the closing entry says why the target no longer holds. The pre-flight check flags a close whose reason is weak but does not block it. An entry that moves work forward without finishing it points at it with a reference and leaves it open. Neither list reaches into a connected repository: an entry retires or replaces entries of its own graph only.

## Status

sdd derives the status from the `closes` and `supersedes` lists of other entries. No file stores it. `sdd show` prints it as `status`, and lists in `sdd view` and `sdd search` show it in braces.

| Status | Meaning |
| --- | --- |
| `open` | a signal that nothing has closed or superseded |
| `active` | a decision that nothing has closed or superseded |
| `settled` | a directive recorded with intent `settled`, finished when written |
| `closed-by <id>` | a later entry closed it |
| `superseded-by <id>` | a later entry replaced it; after several replacements, `sdd show` prints the chain as `superseded-by <id> → <id>` |
| no status | a done, which records a finished act |
| `cascade-closed <id>` | a role whose person's actor entry was closed |
| `cascade-orphan` | a role whose actor name matches no actor entry; `sdd lint` flags it |

Superseding wins over closing: an entry both closed and superseded shows as superseded. When the entry that closed or replaced this one was itself replaced later, the status names the replacement. `sdd search` leaves superseded entries out unless you add `--include-superseded`.

## Attachments

An entry can carry files: the full record behind a short entry, such as a design write-up, meeting excerpts or research notes. They live in a directory named after the entry, next to its file:

```text
.sdd/graph/2026/11/04-091530-d-tac-k2m/meeting-notes.md
```

The entry text links each file, for example `[meeting notes](./04-091530-d-tac-k2m/meeting-notes.md)`. `sdd show` lists the files under `attachments`, and `sdd search` searches their text too.

## Kind-specific fields

Some kinds carry fields of their own:

- `intent` on a [directive](/sdd/reference/entry-kinds/#directive): `pending`, `guiding` or `settled`, the directive's posture.
- `canonical` and `aliases` on an [actor](/sdd/reference/entry-kinds/#actor): the name the person is listed under in participants, and other names they go by.
- `actor` on a [role](/sdd/reference/entry-kinds/#role): the canonical name of the person the role belongs to.
- `actors`, `when` and `involvement` on a [focus](/sdd/reference/entry-kinds/#focus): who carries it, the period it covers, and the entries it advances, each with its own people and period where they differ.
- `index` on a [fact](/sdd/reference/entry-kinds/#fact): a title and a topic under which agents find the fact before anyone asks for it.
- `topics` on an [annotation](/sdd/reference/entry-kinds/#annotation): the labels it assigns to the entries it points at, or with `members` to some of them.
- A [procedure](/sdd/reference/entry-kinds/#procedure) carries its workflow definition in its header: `canonical`, `class`, `params`, `state` and `steps`.

One more field can appear on any entry: `preflight: skipped` marks an entry written without the pre-flight check.
