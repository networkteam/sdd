---
type: signal
layer: process
kind: fact
override: closed
confidence: high
topics:
    - engine/base-facts
    - type-system/kinds
summary: >-
    An actor declares a participant's identity. Names can change. Pins
    link entries to the actor through renames, mergers and retirement.
---

# Declaring a participant — the actor kind

An actor records who a participant is: a person, a team, a model family — any identity the graph attributes work to. It is a signal — an identity declared, not something committed to — and declaration is the point: participants are declared, never inferred. An entry may name a participant before any actor declares them, and a later actor can declare it as a canonical or alias; until then the name attributes work without saying who is behind it. Its reader arrives asking three things — who is this, what name does the graph know them by, and which other names resolve to them — and a good actor is the shortest record that answers all three.

**Names and pins.** Use a name the participant recognizes as their canonical name. Check existing actors and aliases first. One actor comprises all the actor entries connected by supersession, including merges. A rename changes the displayed name. Another person may take the old name.

A name can be a canonical or alias in this graph or a dependency. Capture writes the current canonical and pins the actor entry that matched. The `actor_ids` map covers participants and actors on a focus or involvement. A role pins its actor through a ref. Unresolved names stay as given without a pin. When a name is ambiguous, show the candidates. A participant can precede their actor entry.

**Introduce the canonical in the prose.** One sentence is enough — "Yusuf is a master baker trained in Gaziantep, twenty years at his family's bakery before this one" — but it must be there: a capture that names the canonical only in the entry's fields is an identity record with no readable identity, and bare naming with nothing behind it — "actor: Yusuf" — is a defect of its own. The prose grounds who this is for a future reader with no outside context — affiliation, background, the expertise they bring from elsewhere — and it is also where mutable context lives: a job title, an organization, a current focus change too often to be worth a fresh entry, and sit in the prose precisely because they change without the identity changing.

**Identity here, not work here.** The body describes who the participant is independent of the work in this project; what they do inside it is a role, a separate entry bound to the actor. In a village bakery, "Marta — trained mezzo, twelve years in the city opera chorus, teaches music at the Gymnasium" is an actor; "Marta selects the repertoire for the winter concert" is her role. People naturally describe a participant in mixed terms, and that is normal — it means two entries, not a blend. The actor is drafted first, so the role can refer to it; capturing both is the default, and deferring the role is an explicit call, never a silent drop of what the person volunteered.

**Aliases.** Record other names the participant uses, such as a signature or chat name. Use each spelling once and say where it occurs.

**Declare the identity that persists.** Humans and non-humans are actors alike — a person and the model family assisting the project both participate. For anything non-individual, declare the stable identity over the momentary instance: the model family rather than one working session, the team rather than tonight's roster. An identity scoped to a moment forces a new actor every time the moment changes, and attribution scatters across handles that were never really different participants.

**Who participates is how the project works.** An actor describes the project's working fabric, not any piece of the work — it is pinned to the process layer, whatever depth the participant's own work runs at. A person doing strategic thinking is not a strategic-layer entry.

**Retirement and return.** Only an actor may supersede an actor. A directive closes the current actor entry when the participant leaves. Superseding a retired actor records a return. Roles closed by the retirement reopen. Roles withdrawn separately stay closed.

{{ .Mechanics }}
