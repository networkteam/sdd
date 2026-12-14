# Local summary specimens

Three captures in one session in this repository, December 2026. Each summary was generated locally through the configured OpenAI-compatible endpoint: provider `openai`, model alias `dynamic/sdd-llm`, variant `reasoning_effort=low` (from `.sdd/stats/llm.jsonl`). The bodies are the entries themselves.

## 20261203-192929-s-tac-7bt (gap)

Generated; the capture's summary check passed it as faithful, and it was replaced afterwards through the CLI:

> Signals a gap in `sdd view`: repeated filters holding a single value (`type()`, `layer()`, `since()`, `topic()`, `not(layer())`, `not(topic())`) overwrite earlier calls instead of intersecting, so layouts cannot chain two of the same filter. This contradicts the cumulative-intersection semantics stated in the view plan (20260506-151345-d-tac-uww) and promised by the fact agents read (20260717-110000-s-prc-vwg), and revisits last-write-wins behavior the `not()` done signal (20260507-214631-s-tac-2b0) recorded as deliberate. Fix candidates remain open: implicit conjunction, explicit combinators, and a warning for never-matching chains.

Defect: the first sentence opens with "Signals a gap in", a type label, instead of the substance.

## 20261209-113654-d-tac-tgr (directive)

Generated:

> This decision commits `sdd view` filter sections to plain conjunction semantics: every filter must hold regardless of name or position, multi-argument filters match any argument, repeated settings keep their last call, and shortcuts are equivalent to their written-out expansions. It resolves the overwrite gap where repeated single-value filters discarded earlier calls (20261203-192929-s-tac-7bt) and restores the intersection rule the view plan originally specified (20260506-151345-d-tac-uww). The directive also requires the rendered view reference (20260717-110000-s-prc-vwg) to display shortcut expansions, and adds type-system-based warnings for filters that can never hold or contribute.

Defects: opens with "This decision commits"; drops the body's "which later filters can only narrow", the core of the shortcut rule; drops the warning for filters that rule nothing out.

Corrected at the summary check:

> Filters in an `sdd view` section combine by plain conjunction: every filter must hold regardless of name or position, multi-argument filters match any argument, repeated settings keep their last call, and a shortcut is its expansion, which later filters can only narrow. It resolves the overwrite gap where repeated single-value filters discarded earlier calls (20261203-192929-s-tac-7bt) and returns to the intersection rule the view plan specified (20260506-151345-d-tac-uww). It demands `or()`, `and()` and `not()` around any filter, several arguments for `topic`, `layer` and `type`, shortcut expansions in the rendered view reference (20260717-110000-s-prc-vwg), and warnings, derived from type-system relations alone, for filters that can never hold, rule nothing out, or carry an argument that can never contribute.

## 20261214-133752-s-tac-3t5 (gap)

Generated:

> Tactical gap signal: in `sdd view` layouts, `topic(...)` acts as a shortcut at the start of a section and a filter elsewhere, so the same token means different things by position — e.g. `topic("x"):as-counts` fails while `active:topic("x"):as-counts` works. The gap is grounded in the view reference that lists `topic(L)` both as filter and macro (20260717-110000-s-prc-vwg) and in the conjunction rule that a shortcut is its expansion, making the behavior consistent but invisible in the text (20261209-113654-d-tac-tgr). Expected is that a name means one thing wherever it stands, with the affected shortcut set left open.

Defect: opens with "Tactical gap signal:", a type label.

Corrected at the summary check:

> In `sdd view` layouts, `topic(...)` is a shortcut at the start of a section and a filter anywhere else, so the same text means different things by position: `topic("x"):as-counts` fails while `active:topic("x"):as-counts` works. The view reference lists `topic(L)` both as a filter and as a macro (20260717-110000-s-prc-vwg), and the conjunction rule makes a shortcut its expansion, consistent but invisible in the layout text (20261209-113654-d-tac-tgr). Expected: a name means one thing wherever it stands, `topic(...)` is only a filter, and shortcut names are intuitive and hard to misuse; which shortcuts that touches is open.
