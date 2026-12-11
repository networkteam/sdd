# SDD documentation site

This directory contains the Astro Starlight site. Its content tree is intentionally minimal until the documentation information architecture is settled.

Use the repository's Devbox environment for all development commands:

```sh
devbox run docs:dev
devbox run docs:build
```

The build emits the static site to `website/dist/`. The GitHub Pages workflow publishes it at `https://networkteam.github.io/sdd/`.

## Writing pages

Readers work with SDD through their agent. Describe what they see and do in the dialogue, and name a CLI command where the reader runs it, on pages about the CLI or for a step the agent does not cover. Leave out how the CLI renders something when the page is not about the CLI.

## Entry kind cards

[`src/content/docs/reference/entry-kinds.md`](src/content/docs/reference/entry-kinds.md) has one card per entry kind. A card restates for people what the shipped base facts tell an agent drafting an entry. Cards are written, not generated, and every card element traces to a source:

| Card element | Source |
| --- | --- |
| Header line | Type, and the kind's question verbatim from `kindQuestions` in `internal/basefacts/overview.go` |
| Description | The kind fact's opening paragraph, plus any section that changes which kind a person picks or what they can expect of it |
| Choose it over | Only pair tests stated in the type overview, the discrimination fact or the kind fact. Each bullet gives the condition under which this card's kind wins, then the contrast |
| How it ends | The kind fact's retirement section, checked against "Retirement" in the type overview and against `validateCloses` in `internal/model/graph.go` |
| Example | Written fresh: one generic line showing the kind's defining property. No example-world project, no dialogue transcript |

The facts live in `internal/basefacts/templates/` and render with `sdd show <id>`:

| Fact | ID | Template |
| --- | --- | --- |
| Type overview | `20260812-180000-s-prc-typ` | `overview.md` |
| Discrimination | `20260818-120000-s-prc-dsc` | `discrimination.md` |
| Gap | `20260815-100000-s-prc-gpk` | `gap.md` |
| Fact | `20260816-110000-s-prc-kno` | `fact.md` |
| Question | `20260817-100000-s-prc-qry` | `question.md` |
| Insight | `20260816-100000-s-prc-syn` | `insight.md` |
| Done | `20260812-170000-s-prc-dnk` | `done.md` |
| Actor | `20260818-110000-s-prc-act` | `actor.md` |
| Annotation | `20260818-110500-s-prc-ann` | `annotation.md` |
| Directive | `20260815-110000-s-prc-drk` | `directive.md` |
| Activity | `20260818-110200-s-prc-dsp` | `activity.md` |
| Plan | `20260818-100000-s-prc-spc` | `plan.md` |
| Aspiration | `20260818-110400-s-prc-asp` | `aspiration.md` |
| Focus | `20260818-110300-s-prc-foc` | `focus.md` |
| Role | `20260818-110100-s-prc-rol` | `role.md` |
| Procedure | `20260813-170000-s-prc-prd` | `procedure.md` |

Contract is retired and takes no new entries, so the page has no card for it.

Each card is a `KindCard` in `entry-kinds.mdx`: the description is its body, "Choose it over" its `choose` prop, and "How it ends" and the example its `ends` and `example` slots. The type and question come from `src/components/kinds/kinds.ts`, which also feeds the overview tiles.

Leave out what only the drafting agent needs: how to word or ground the body, where figures and evidence go, topic and layer craft, and the facts' Mechanics sections. Where a fact and the code disagree, the card states what the code allows, and the disagreement is raised against the fact.

To check for drift, diff the facts since the cards last changed, `git log -p <card-commit>.. -- internal/basefacts/templates/ internal/basefacts/overview.go`, and reread each affected card element against its source above.

## Entry structure page

[`src/content/docs/reference/entry-structure.mdx`](src/content/docs/reference/entry-structure.mdx) explains every part of an entry; for the kind it shows the kind tiles and links to the cards. Like the cards, it is written, not generated, and every section traces to a source:

| Section | Source |
| --- | --- |
| Header example | Written fresh, in the field order of `showEnvelope` in `internal/presenters/show.go` |
| ID and time | `ParseID`, `GenerateIDAt` and `RandomSuffix` in `internal/model/entry.go`, the suffix length in `internal/handlers/handler_new_entry.go`; `ParseEntry` takes the time from the ID |
| Type and kind | The type overview's opening; the tiles are `KindOverview` with `cardsHref`, fed by `src/components/kinds/kinds.ts` |
| Layer | The five one-liners of the type overview; the layer remarks in the gap, fact, insight, question, aspiration and focus facts; `processPinnedKinds` in `internal/model/construction.go`. Examples written fresh, as something a person says |
| Confidence | The values in `TypeConfidence` (`internal/engine/types.go`); the scale in the capture procedure's assemble unit; the confidence remarks in the gap, fact, insight, aspiration and role facts |
| Participants | The capture procedure's participants lane and the directive `20261106-174926-d-cpt-kx0` |
| Topics | `internal/model/topic_path.go` for the path rule, case and prefix matching (`HasPrefix`); the capture procedure's topics lane; `EffectiveTopics` in `internal/model/focus.go`. Tree written fresh |
| Summary | `internal/llmops/summary_templates/`; the capture procedure's verifySummary unit; `sdd summarize` |
| References | The reference-kind fact (`refkinds.md`), kind by kind, with the pairs `surfaces`/`surfaced-by` and `depends-on`/`required-by` together. Examples written fresh |
| Closes and supersedes | `validateCloses`, `validateSupersedes` and the cross-repository lifecycle check in `internal/model/graph.go`; the directive `20260820-151100-d-cpt-304`, which sets the three refused closes |
| Status | `DerivedStatus` in `internal/model/status.go`; the `--include-superseded` flag of `sdd search` |
| Attachments | The capture procedure's attachments lane; attachment chunks in the search index |
| Kind-specific fields | The `frontmatter` struct in `internal/model/entry.go`; one line per field, linking the kind's card |

The capture procedure is `internal/baseprocedures/entries/20260703-094500-d-prc-cap.md`; the facts are listed under [Entry kind cards](#entry-kind-cards).

The layer, confidence and topics sections state nothing beyond these sources, which hold no detailed account of those fields yet (`20261201-202524-s-tac-66y`). Where a fact and the code disagree, the page states what the code allows: the type overview's retirement line names one of the three refused closes, and the page follows `validateCloses` and `20260820-151100-d-cpt-304` (recorded as `20261201-204546-s-tac-xn2`).

To check for drift, diff the sources since the page last changed and reread each affected section:

```sh
git log -p <page-commit>.. -- internal/basefacts/ internal/baseprocedures/entries/20260703-094500-d-prc-cap.md \
  internal/model/entry.go internal/model/construction.go internal/model/graph.go internal/model/status.go \
  internal/model/topic_path.go internal/model/focus.go internal/presenters/show.go \
  internal/llmops/summary_templates/ internal/engine/types.go
```

Then run `sdd show` on the two directives above to see whether a later entry closed or superseded them.

## LLM tools compatibility

`@wave-rf/starlight-llm-tools` 0.3.1 omits Astro's `base` path from absolute links in its generated Markdown and LLM manifests and from the Copy Markdown fetch URL. The package's `postbuild` step runs `scripts/finalize-build.mjs` to correct and verify those generated links. Remove the compatibility rewrite once the plugin handles non-root deployments itself.

## Reviewing pages with annotations

`astro dev` adds a review layer to every page for commenting on passages. The production build contains none of it. Comments are stored in `website/.annotations.json`, which git ignores.

Start the dev server with `devbox run docs:dev` and open a page.

- **Add.** Select text in the page content and click **Comment**. Save with the button or Cmd/Ctrl+Enter.
- **Find.** Commented passages are highlighted. Click a highlight, or the **Comments** button at the bottom right, to open the list. **This page** lists the current page's comments; **All pages** lists every page's, with a link to each page.
- **Edit, resolve, delete.** Each comment in the list has a button for each. Resolved comments stay hidden until you check **Show resolved**. Uncheck **Highlights** to read the page without them.
- **Orphaned comments.** A comment stores its quote, the text just before and after it, and the nearest heading. On load the page searches for the quote again. When the quote is gone, the list marks the comment orphaned and keeps its original quote, and the **Comments** button shows a red dot. Click **Re-attach**, select the new passage and click **Attach here**, or delete the comment.

Agents read and update comments without a browser:

```sh
node website/scripts/annotations.mjs list                    # open comments
node website/scripts/annotations.mjs list --all --json       # resolved ones too, as JSON
node website/scripts/annotations.mjs list --page getting-started
node website/scripts/annotations.mjs resolve <id>
node website/scripts/annotations.mjs reopen <id>
node website/scripts/annotations.mjs delete <id>
```

`list` prints each comment's id, status, anchor state, page with its source file, nearest heading, quote and comment. It checks anchors against the page as the running dev server renders it, found through `website/.astro/dev.json` or given with `--server <url>`. Without a running dev server the anchor state is `unchecked`. Resolve a comment once it is addressed rather than deleting it, so the reviewer sees it marked resolved.

The code is in `integrations/annotations/` and `scripts/annotations.mjs`.
