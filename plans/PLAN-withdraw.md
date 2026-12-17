# Let the agent withdraw what it asked or proposed

State: `Done: plan approved 2026-12-14; milestone 1 built, /simplify applied, unit and targeted browser tests green. full browser suite green (2026-12-14, 28 min). Next: the reviewer's word on pushing.`

The agent can add suggestions, quizzes, question sets and walkthroughs, but it can't take one back. When the text under an item changes, the item stays on the page with an "outdated" badge or a warning. When the plan changes direction and the text doesn't, the item keeps looking current. Either way the reviewer spends time on work the agent no longer wants. This plan adds one command, `handcar withdraw`, and teaches the skill when to use it, so the agent clears these items on its own.

```bash
handcar withdraw --out "$STORE" --reason "The paragraph it edited was cut." s-3 q-refresh
handcar items --out "$STORE" --json     # what the agent has out, and what went outdated
```

## Progress

| Phase | What | Status |
|---|---|---|
| Audit | Check the three assumptions against the code | done 2026-12-14 (one drifted: decision 12) |
| 1 | Record, stamp on load, skip in counts and snapshot | done 2026-12-14 |
| 2 | Collapsed line in four templates, CSS, goldens | done 2026-12-14 |
| 3 | `withdraw` and `items` commands, `files_changed.outdated` | done 2026-12-14 |
| 4 | Skill, reference, `docs/cli.md` | done 2026-12-14 |
| 5 | `/simplify`, full browser suite | done 2026-12-14 |

## Decisions

```mermaid
flowchart LR
  A[agent] -->|handcar withdraw id + reason| W[withdrawn.jsonl]
  W --> L[server load]
  L -->|card| C[collapsed line: Withdrawn + reason]
  L -->|snapshot| S[item leaves the agent's work]
  A -->|re-submit same id, new content| R[item comes back]
```

1. One verb for every kind: `handcar withdraw [--out] --reason "…" <id>...`. It finds each id's kind through `review.ResolveTarget`.
2. It can withdraw these kinds:
   - a suggestion;
   - a whole quiz (`<quiz>`) or one question (`<quiz>:<question>`);
   - a question set;
   - a whole walkthrough (`<explain>`) or one step (`<explain>:<step>`).
3. `--reason` is required, and it is what the collapsed card shows.
4. It refuses three kinds of id, and names the reason in the error:
   - a comment id, because comments are the reviewer's;
   - a learner-asked set (`FromLearner`), because the learner owns it;
   - an accepted suggestion that is applied, because the edit is already on disk. Run `handcar reverted` after restoring the text, then withdraw.
5. Withdrawals go in a new agent-owned, append-only `withdrawn.jsonl`: one line per id, last write wins. It works like `applied.jsonl`.
6. Each withdrawal is pinned to the item's content fingerprint. When the agent re-submits the same id with new content, the item comes back. `handcar withdraw --undo <id>` brings back an item unchanged.
7. The reviewer sees the card collapsed to one muted line: "Withdrawn by the agent", the reason, and a Show toggle that opens what it said. (The reviewer chose this on 2026-12-14.)
8. A withdrawn item leaves the snapshot:
   - an accepted but unapplied suggestion leaves `suggestions`;
   - a sent set leaves `questions`;
   - a quiz or question leaves `quizzes`.
9. The reviewer's answers to a withdrawn quiz question or set stay on disk. They are evidence for the learner; only the card and the snapshot change.
10. A set asked in a thread (`for`) gets a thread entry, "Withdrew: <reason>". `appendAsk` wrote "Asked: …" there, and without the entry the thread would still wait on a question that is gone.
10a. Withdrawing a whole quiz or walkthrough withdraws its questions or steps, with its reason. (Added while building.)
11. Withdrawing one alternative in a suggestion group withdraws only that one. The agent lists the others' ids to withdraw them too.
12. A new `handcar items [--json]` lists the agent's open items with their state: `outdated` (anchor lost), `answered`, `withdrawn`. A walkthrough reports `outdated` per step, from its anchors. (Changed while building: the CLI can't compute the server's whole-tree `stale` fingerprint.) The snapshot carries only decided suggestions and sent sets, so without the listing the agent can't see what went outdated.
13. The `files_changed` event gains `outdated`: the ids of the agent's items whose text that change removed. The skill acts on it without a poll.
14. The skill tells the agent:
    - when to withdraw: after `files_changed` lists outdated items, after its own edit makes an item moot, and when the direction changes;
    - to revise an item (same id) when it still has a job but its text is wrong, and to withdraw it when it has no job left;
    - to withdraw first, then ask or suggest the replacement under a new id.

Rejected alternatives are in the [appendix](#appendix-rejected-alternatives).

## Files to modify

- `withdraw_cmd.go` new?, `withdraw_cmd_test.go` new?: the command, its refusals, `--undo`. Decisions 1 to 6.
- `items_cmd.go` new?, `items_cmd_test.go` new?: the listing. Decision 12.
- `main.go`: dispatch both verbs. `usage.go`: list them.
- `internal/review/withdrawn.go` new?, `withdrawn_test.go` new?: the record, fingerprint, load and apply. Decisions 5, 6.
- `internal/review/question.go`: `ResolveTarget` learns quizzes, walkthroughs and steps. Decisions 2, 10.
- `internal/review/stream.go`: drop withdrawn items from the snapshot; `outdated` on `files_changed`. Decisions 8, 13.
- `internal/review/controller_status.go` (`signalFingerprint`): watch `withdrawn.jsonl`, so a withdrawal shows without a reload.
- `templates/partials.tmpl` (suggestion, quiz question, question card), `templates/understand.tmpl` (walkthrough, step), `internal/assets/handcar.css`: the collapsed line. Decision 7.
- `testdata/handcar.tmpl.sig.golden`, `testdata/render/*.golden`: regenerated for the new markup, with the diff read.
- `skill/SKILL.md`, `skill/reference.md`: decision 14.
- `docs/cli.md`: both verbs.
- `e2e/e2e_withdraw_test.go` new?: the collapsed card in a real browser.

## Assumptions to verify before building

- `signalFingerprint` re-reads on any change to a named store file, so adding `withdrawn.jsonl` is enough to show a withdrawal live.
- Agent-item anchors (`agentanchor.go`) are up to date when `EmitFilesChanged` runs, so decision 13 can read them there.
- A quiz question and a walkthrough step can't share an id: both use `<parent>:<child>`, and quiz and walkthrough ids come from one generator (`newCommentID`) or the agent. Check what the agent may pass, and refuse a clash in `withdraw`.

## Acceptance criteria

- [x] `/simplify` on the diff.
- [x] `TestWithdraw_EachKind`: each kind in decision 2 is withdrawn, and a second run is a no-op.
- [x] `TestWithdraw_Refuses`: a comment, a learner set and an applied suggestion are refused, with nothing written.
- [x] `TestWithdraw_ReasonRequired`: no `--reason` fails.
- [x] `TestWithdrawn_RevisionRevives` and `TestWithdraw_Undo`: decision 6.
- [x] `TestStream_WithdrawnLeavesSnapshot`: decision 8, for each of the three fields.
- [x] `TestWithdraw_ThreadEntryForSet`: decision 10.
- [x] `TestItems_JSON`: decision 12, with an outdated suggestion. (A lost walkthrough step: `TestStream_FilesChangedOutdated`.)
- [x] `TestStream_FilesChangedOutdated`: decision 13.
- [x] `TestE2E_Withdraw`: a suggestion, a quiz question, a set and a walkthrough step each collapse live, with no reload, and Show opens the original.
- [x] `make tmpl-check` and `GOWORK=off go test -run 'TestTemplate.*Golden' .` pass after the goldens are regenerated.
- [x] `TestUsage*` and the skill tests pass with the new verbs documented.
- [x] `handcar check` is clean on `skill/SKILL.md`, `skill/reference.md`, `docs/cli.md`.
- [x] `GOWORK=off go test ./...` and the full browser suite pass once on the branch.

## Constraints

- The server never rewrites `suggestions.jsonl`, `quiz.jsonl`, `questions.jsonl` or `explain.jsonl`; a withdrawal is a separate file.
- A withdrawal never deletes the reviewer's data: answers, decisions and threads stay.
- No custom JS: the Show toggle is `<details>` or an existing `lvt-el` pattern.
- Templates are whitespace-significant: hand-format, run `make tmpl-check`.

## Known gaps

- The agent can't take back a thread reply or a `done` mark it made by mistake. Both are milestone 2 below, so this plan stays one review.

## Milestone 2: replies and done marks

- `handcar withdraw` on a thread reply: thread entries have no id today, so it needs one.
- `handcar done --undo <id>`: returns a comment the agent marked done by mistake to the queue.

Written as its own plan once milestone 1 lands.

## Learn

- Withdrawn has to be part of each kind's existing "closed" check (`undecidedIn`, `questionResolved`, `QuizItem.Open`), not a check beside it. `/simplify` found four counters (queue state, pick count, line badges) the first pass missed.

## Risks

- Collapsed cards add a state to four templates and the render goldens. Mitigation: one shared `withdrawnLine` partial, called from each.
- An agent could withdraw too eagerly and hide work the reviewer wanted. Mitigation: the reason is required and visible, Show keeps the original one tap away, and `--undo` brings it back.

## Appendix: rejected alternatives

- **1.** One verb per kind (`suggest --withdraw`, `quiz --withdraw`, …): four flags to learn, and four places for the skill to explain them.
- **3.** An optional reason: a collapsed line with no reason tells the reviewer nothing.
- **5.** A `withdrawn: true` line in each kind's own file: it can't withdraw one quiz question or step without re-writing the whole quiz or walkthrough.
- **7.** Vanish and leave a note in the thread, or vanish silently: the reviewer chose the collapsed line.
- **11.** One id withdraws the whole group: the agent may want to keep one alternative.
- **12.** Put open suggestions and quizzes in every snapshot: it grows every snapshot for a question the agent asks now and then.
- **13.** Withdraw outdated items automatically: an outdated item may still be right after re-anchoring, and the user asked for the agent to decide.
