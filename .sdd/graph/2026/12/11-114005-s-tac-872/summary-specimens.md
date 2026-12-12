# Generated summaries, 04.12.2026, hosted server

Both entries were captured through the hosted server on 04.12.2026. The summaries below are the generated ones the capture's summary check served, verbatim, followed by the corrected summary that replaced each. The model that generated them is not known to the capturing session.

## 20261204-143135-s-tac-i78

### Body

A required `collect` field does not hold its step when the step leaves through `otherwise`. The engine takes that transition as soon as it enters the step, before the field is reported. The procedure spec reference (20260814-100000-s-prc-psr) says required collect fields hold the step until reported.

Observed on 04.12.2026 with a project-authored procedure, `daily-brief`, on the hosted server and on a local `sdd serve` at v0.18.0-alpha.3. Its first step `scope` collects the required state field `since` and has the single transition `otherwise: compose`. The step `compose` injects `viewLayout` with `since("{{.since}}")`. Calling `start_procedure` without params fails with `step compose: inject viewLayout: section 1: since: unrecognized spec "<no value>" (expected YYYY-MM-DD or Nd|Nw|Nm|Ny)`, and the `scope` unit, which tells the agent how to determine the date, is never served. Started with `params: {since: "2026-12-03"}`, the procedure serves `compose` as written. No guard can hold `scope` instead, because `since` is outside the presence vocabulary.

The closed predicate vocabulary is part of the authoring-model gap 20260726-195739-s-cpt-hcp, which counts collect and completeness semantics among what a redesign must settle.

### Generated summary

Signal (gap, tactical): a required `collect` field does not hold its step when the step exits via `otherwise` — the engine takes the transition immediately, before the field is reported. Observed on 04.12.2026 with the `daily-brief` procedure at v0.18.0-alpha.3: starting without params fails with an unrecognized `since` spec and the `scope` unit is never served, and no guard can hold the step because `since` lies outside the presence vocabulary. The gap is grounded in the procedure spec reference's hold-until-reported rule (20260814-100000-s-prc-psr) and relates to the authoring-model gap that counts collect semantics among what a redesign must settle (20260726-195739-s-cpt-hcp).

Defects: opens with the label "Signal (gap, tactical):" instead of the substance; drops the hosted server from where it was observed.

### Corrected summary

A required `collect` field does not hold its step when the step leaves through `otherwise`, because the engine takes that transition as soon as it enters the step. Observed on 04.12.2026 with the project procedure `daily-brief` on the hosted server and on a local `sdd serve` at v0.18.0-alpha.3: starting it without params fails with an unrecognized `since` spec, its `scope` unit is never served, and no guard can hold the step because `since` is outside the presence vocabulary. The expected side is the procedure spec reference's rule that required collect fields hold the step until reported (20260814-100000-s-prc-psr); the closed vocabulary is part of the authoring-model gap 20260726-195739-s-cpt-hcp.

## 20261204-143200-s-tac-kys

### Body

A `start_procedure` call that returns an error can leave the started instance running, and the caller learns of it only from a later junction serve. Observed on 04.12.2026 with a local `sdd serve` at v0.18.0-alpha.3. Starting a project procedure whose second step failed its inject returned only the error `step compose: inject viewLayout: section 1: since: unrecognized spec "<no value>" (expected YYYY-MM-DD or Nd|Nw|Nm|Ny)`, with no instance handle. The next junction serve of the session listed the instance as an open thread at `compose`.

Sessions are to fail cleanly and reach a defined end state (20260727-224047-d-cpt-u8o). A start that returns an error should leave no running instance.

### Generated summary

Signal (tactical gap): a failing `start_procedure` call leaves the started instance running, with the error response carrying no instance handle; the caller only discovers it when a later junction serve lists the instance as an open thread at `compose`. Observed 04.12.2026 on a local `sdd serve` at v0.18.0-alpha.3, when a project procedure start failed at its second step's inject. This violates the clean-failure expectation that sessions always reach a defined end state (20260727-224047-d-cpt-u8o) — an error return should leave no running instance.

Defects: opens with the label "Signal (tactical gap):" instead of the substance; states "leaves" where the body says "can leave", a claim stronger than the body.

### Corrected summary

A `start_procedure` call that returns an error can leave the started instance running, and the caller learns of it only from a later junction serve, because the error carries no instance handle. Observed on 04.12.2026 with a local `sdd serve` at v0.18.0-alpha.3, when a project procedure's start failed at its second step's inject and the next junction serve listed the instance as an open thread at `compose`. Sessions are to fail cleanly and reach a defined end state (20260727-224047-d-cpt-u8o), so a start that returns an error should leave no running instance.
