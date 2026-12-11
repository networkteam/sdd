# View filter combination — design record

## Trigger

A session in another project chained two `not(topic(...))` filters and only the last one applied (gap 20261203-192929-s-tac-7bt). The view grammar had no single rule for a repeated filter.

## Behavior before this decision

| Filter | Repeated call |
|---|---|
| `kind`, `intent`, `participant` | all must hold |
| `topic`, `layer`, `type`, `since` | last call wins |
| `not(kind)`, `not(intent)` | exclusions add up |
| `not(topic)`, `not(layer)` | last call wins |
| `id` | lists merge |
| settings (source, rank, n, skip, group, expand, name, brief, render) | last call wins |

The view plan's design record (20260506-151345-d-tac-uww, section 2) specified: "Filters stack additively (intersection). Multiple `kind(...)` filters intersect; `kind(K1, K2)` within one filter is disjunction. Non-filter modifiers (rank, page, name, render) apply last-write-wins per modifier kind. Macros expand first; user modifiers append." The overwrite rows are drift from storing those filters as one value; the done for `not()` (20260507-214631-s-tac-2b0) recorded last-write-wins for `not(topic)` and `not(layer)` on that storage ground. Making repeated `kind()` intersect (20260507-121738-s-tac-9js) was a return to the specified rule, for the "take a shortcut, then narrow it" use.

## Evidence: layouts in use

125 layout sections were collected: 89 distinct layouts from agent transcripts in this and other projects, plus the layouts procedures serve, the view reference examples and the docs. Four repeat a filter in one section: three stack `not(intent(...))`, which already worked, and one stacks `not(topic(...))`, the reported bug. One adds a filter a shortcut already carries (`aspirations:active` in the shipped readiness layout), which changes nothing. No collected layout other than the broken one changes under any of the rule sets below.

## Rule sets weighed

All four were run on a 51-entry sample graph over a catalog of 45 real and plausible layouts.

- **Minimal fix**: today's table, with every `not(...)` adding up. Changes nothing else, but leaves a per-filter table no one can state in a sentence.
- **Same-name override**: a repeated positive filter replaces the earlier one; `not`, `or`, `and` add up. Dropped: `topic(a):topic(b)` written to mean "both" silently means the second, `participant(a):participant(b)` drops the first, the deliberate `kind()` rule reverses, order starts to matter, and "same name" needs definitions (is `not(topic)` a topic filter?).
- **Shortcuts yield**: conjunction, except that a filter written after a shortcut replaces the shortcut's own filter of the same name. Keeps `done:since("90d")` widening. Dropped by Christopher: more complicated and less intuitive for little gain; to change a shortcut's filter, write the expansion instead of appending a filter that has no effect.
- **Pure conjunction**: chosen.

## The rule

1. Every filter in a section must hold. Filter order does not matter.
2. A filter with several arguments holds when any of them matches. `topic`, `layer` and `type` accept several arguments, like `kind`.
3. `not()`, `or()` and `and()` combine filters. `not()` accepts any filter, including `active`, `since`, `or()` and `and()`. `and()` is only needed inside `or()` or `not()`.
4. Settings keep their last call.
5. A shortcut is its expansion, written in its place. Filters after it narrow it; settings after it replace its settings. To widen or change a shortcut's filter, write the expansion out.
6. The view reference shows each shortcut's expansion, rendered from the shortcut definitions so the two cannot drift. No expansion echo in view results; whether agents use the reference is left to observation.
7. View results warn about ineffective filters (see below). A layout without them stays silent.

## Accepted changes against today

- `done:since("90d")` and `insights:since(...)` no longer widen the shortcut's 30-day window.
- `topic`, `layer`, `type`, `since` repeated by the author must all hold.
- Repeated `id()` lists intersect instead of merging.

None of these appear in the collected layouts.

## Warning check

A section is a formula over a few facts about a hypothetical entry: kind, layer, intent, age bucket per `since` cutoff, which listed ids, topics and participants it carries, and whether it is active or indexed. The type system fixes their relations:

- a kind implies a type; an intent implies a directive; `indexed` implies a fact;
- an id encodes type and layer;
- a topic path implies its prefixes; `untagged` excludes every topic;
- `since` cutoffs are ordered.

Enumerating every combination these relations allow decides, without graph data, for each filter in order:

- **can never hold**: no combination satisfies it together with the filters before it;
- **no effect**: the filters before it already ensure it;
- and for each argument of a multi-argument filter or `or()`, whether it **can never contribute** given what comes before.

Checking each filter only against what comes before it keeps drill-downs quiet: `topic("engine"):topic("engine/base-facts")` is not flagged, though its first filter is implied by its second. Nesting of `and`, `or` and `not` only lengthens the per-combination evaluation; cost grows with the number of distinct topics and participants in a section (two to that power).

A prototype checked all 171 sections in about 10 ms. Catalog findings were exactly the intended ones: `done:since("90d")`, `insights:since("2026-01-01")` and a wider second `since` have no effect; `signals:kind(plan)`, `layer(stg):layer(cpt)`, a served lane with an appended `kind(plan)`, and `topic("engine/base-facts"):not(topic("engine"))` can never hold; one id in a repeated list can never contribute. No `and`/`or`/`not` layout was flagged wrongly. In the collected layouts it flagged the readiness layout's `aspirations:active` (no effect), an agent's `kind(d)` (type confused with kind), two deliberate sanity checks, and a probe excluding all three directive intents.

Limits:

- The check trusts the type system's invariants; older entries can break them (the intent probe was looking for exactly such directives), so a warning is a strong hint, not proof.
- How a date cutoff relates to a duration cutoff depends on today's date.
- Relations in the data itself, such as two topics never co-occurring, stay unknowable; `topic(a):topic(b)` is never flagged.

## Side finding, not decided here

`topic(L)` at the start of a section is a shortcut that brings a rank, so `topic("x"):as-counts` fails with "as-counts is mutually exclusive with rank", while `active:topic("x"):as-counts` works.
