# Plan: rename prereview to handcar

State: approved 2026-12-13. Done: Phases 1–3; the repository is renamed
(2026-12-14). Next: Phase 4, the PR, its merge and the first handcar release.

The tool now runs the whole loop with `exec`: the agent builds, the reviewer
reviews, and they take turns until the change ships. A handcar is the rail
cart two people drive by pumping one lever in turns. "prereview" names only
the review half.

The rename ships as one milestone and one release. Every user who installed
prereview keeps a working setup with no step of their own: the old command,
the old store folder, the old variables and the old install paths go on
working.

## Decisions

Rejected alternatives and reasons are in [Appendix A](#appendix-a-alternatives),
keyed by number.

1. Everything says handcar: the command, the review page, the docs. The word
   "prereview" is dropped and stays only in compatibility code.
2. Bare `handcar [target]` opens a review, as `prereview [target]` does today.
   `handcar review [target]` does the same.
3. The repository becomes `livetemplate/handcar` and the module
   `github.com/livetemplate/handcar`.
4. No custom domain. The landing page is `https://livetemplate.github.io/handcar/`.
5. The trademark search is the user's. It gates Phase 4 (repository rename and
   release), not the code work.
6. One binary. Run under the file name `prereview`, it works as handcar and
   prints one stderr line naming the new command. No separate shim program.
7. Every name with an old form reads the new form first, then the old one:
   variables, store folder, repository config, per-user folders.
8. A new review store is `.handcar/`. An existing `.prereview/` is used when
   `.handcar/` is absent, and never moved.
9. Variables handcar sets for user commands (`_BRANCH`, `_COMMIT`, …) are set
   under both prefixes.
10. One package, `internal/names`, holds every name with an old form: `Env`
    reads `HANDCAR_*` then `PREREVIEW_*`, and the store folder, config file,
    per-user folder and command names live beside it. Every
    `os.Getenv("PREREVIEW_…")` in non-test code goes through it.
11. The first handcar release publishes each archive twice: `handcar_<v>_…`
    with a `handcar` binary, and `prereview_<v>_…` with the same binary named
    `prereview`, so old binaries self-update.
12. A self-updated `prereview` binary puts a `handcar` hard link beside itself
    (a copy if linking fails) when the folder is writable, and says so once.
    Installed by Homebrew or Scoop, it only names the manager's install command.
13. The old-name archives stop after two minor releases. The fallbacks in
    decisions 7 and 8 stay.
14. Homebrew: `Formula/handcar.rb`, plus `formula_renames.json` mapping
    `prereview` to `handcar`, so `brew upgrade` moves users across.
15. Scoop: `bucket/handcar.json`. `bucket/prereview.json` goes on installing
    the `prereview` build, whose notice says to run `scoop install handcar`.
16. Skills, hooks and memory blocks migrate on install and on the startup
    sync: entries with the old markers are replaced, never duplicated.
17. Internal names are renamed too: `/handcar.css`, `/handcar-handlers.js`, the
    `"handcar"` template set, `HandcarState`, the cookie prefix, the
    localStorage key. A drawer width saved under the old key is lost.
18. Text handcar wrote into the world (the goal marker in issues,
    `applied.jsonl`) is read in both forms; new text uses the new form.
19. The landing page is plain HTML and CSS in `site/`, published by a
    `pages.yml` workflow. It starts from `mockups/handcar/hero-light.html`.
20. The repository is renamed first, before the PR's CI runs and before the
    release. GitHub redirects the old name, so nothing installed breaks, and
    CI's install test needs the new name to exist.

### How existing installs reach handcar

```mermaid
flowchart LR
  A[prereview binary] -->|self-update| B[prereview archive]
  B --> C[handcar binary named prereview]
  C -->|first run| D[handcar link beside it]
  E[brew upgrade] -->|formula_renames| F[handcar formula]
  G[scoop update prereview] --> H[handcar archive with two shims]
  I[install.sh at old URL] -->|repository redirect| J[handcar archive]
```

## Files to modify

Mechanical: the module path in 274 Go files, and "prereview" in prose across
about 660 files (6,467 mentions). The files below carry a decision.

- `go.mod`, every import: module path (3).
- `main.go`: notice when run as `prereview` (6), first-run `handcar` link (12),
  `review` verb (2), flag help.
- `internal/names/` (`new?`): every name with an old form (10).
- `store.go`, `internal/library/library.go`, `internal/library/evidence.go`
  (`StoreDir`), `store_dir.go`: new folder names with fallback (7, 8).
- `gitdiff/gitdiff.go:317`, `gitdiff/nogit.go:61`,
  `internal/review/controller_versions.go:135`: exclude both store names; use
  the constants instead of literals (8).
- `siteconfig.go`, `internal/execrun/quiz.go:38`, `internal/execrun/stack.go:61`:
  `.handcar.yml`, then `.prereview.yml` (7).
- `internal/update/update.go`: repository path, asset name, binary name, cache
  folder with fallback, package-manager commands (11, 12).
- `internal/execrun/send.go:333`, `internal/execrun/tracker.go:404`,
  `clients.go:302`: set both prefixes (9).
- `internal/execrun/claude.go:239`: allowed tools built from `Command`, not the
  literal `prereview` (6).
- `internal/execrun/goalchange.go:37`, `internal/review/accept_write.go:137`,
  `internal/skills/importer.go:44`: read both forms (18).
- `internal/skills/claudehook.go`, `internal/skills/memory.go`, `clients.go`,
  `skill.go`: new markers and paths, old ones recognised and replaced (16).
- `skill/`, `internal/execrun/prompts/`, `internal/review/builtin_*/`,
  `internal/skills/generate.go`: the command and the name in agent text (1).
- `templates/`, `server.go`, `usage.go`, `internal/assets/`, `internal/proxy/`,
  `handlers/src/`, `gitdiff/viewportunits.go`: page names (17).
- `.goreleaser.yml`, `release.sh`, `install.sh`, `.github/workflows/ci.yml`,
  `.github/workflows/release.yml`, `Makefile`, `.gitignore`: packaging (11, 14, 15).
- `Formula/formula_renames.json` (`new?`), `bucket/prereview.json`: package
  moves (14, 15).
- `site/` (`new?`), `.github/workflows/pages.yml` (`new?`): landing page (19).
- `README.md`, `docs/`, `CLAUDE.md`, `docs/*.gif`: the name and re-recorded
  GIFs (1).
- `testdata/render/*.golden`, `testdata/prereview.tmpl.sig.golden`: regenerated
  (17).

## Assumptions to verify before building

| # | Assumption | How to check | Severity | Status |
|---|---|---|---|---|
| A1 | Go's `http.Client` follows the API's 301 for a renamed repository, so old updaters keep working | `TestCheckForUpdate_FollowsRename`; Phase 4 runs a v0.42.0 `--update` after the rename | high | done: the old API path answers 301 and resolves to the release (2026-12-14) |
| A2 | `raw.githubusercontent.com/livetemplate/prereview/main/install.sh` redirects after the rename | Same scratch repository, `curl -sI` | high | done: the old raw URL still serves install.sh after the rename (2026-12-14) |
| A3 | Homebrew honours `formula_renames.json` in a tap added with an explicit URL | CI step "formula_renames.json moves a prereview install" (`brew migrate`) | high | in CI |
| A4 | Scoop's `bin` accepts an alias | Dropped: goreleaser cannot write one, so decision 15 changed | medium | closed |
| A5 | `go install github.com/livetemplate/prereview@latest` still resolves to the last old tag, not an error | Run it after the scratch rename | low | open |

## Acceptance criteria

- [ ] `/simplify` on the full diff.
- [ ] `GOWORK=off go test ./...` and the full browser suite pass.
- [ ] `git grep -n prereview -- ':!*_test.go' ':!PLAN-*' ':!internal/envname'`
  lists only compatibility code and the changelog.
- [ ] `TestEnvName_Fallback`: `HANDCAR_X` wins, `PREREVIEW_X` is used when it is
  unset.
- [ ] `TestStoreDir_UsesExistingPrereview`: a repository with only
  `.prereview/` keeps using it; one with neither gets `.handcar/`.
- [ ] `TestDiff_ExcludesBothStores`: neither folder appears in the file list,
  the version snapshots or an exec commit.
- [ ] `TestSiteConfig_OldName` and the exec readers in `quiz.go` and
  `stack.go` take `.prereview.yml` when `.handcar.yml` is absent.
- [ ] `TestClaudeHook_MigratesOldMarker`, `TestMemoryBlock_MigratesOldMarker`:
  one entry after install over an old one, in a temporary `HOME`.
- [ ] `TestSkillSync_RemovesOldSkill`: `skills/prereview` is gone and
  `skills/handcar` exists, for every client in `clientTargets()`.
- [ ] CI's goreleaser job: both archive names exist, each holds its own
  binary name, and `checksums.txt` lists both (old binaries' update path).
- [ ] `TestRunAsPrereview_LinksHandcar`: run as `prereview` in a temporary
  folder creates `handcar` and prints one stderr line, nothing on stdout.
- [ ] `TestExecEnv_BothPrefixes`: a send command sees `HANDCAR_BRANCH` and
  `PREREVIEW_BRANCH`.
- [ ] `TestGoalMarker_OldForm`: an issue body with the old marker splits.
- [ ] CI's goreleaser job lists `Formula/handcar.rb`, `bucket/handcar.json`
  and both archive names.
- [ ] `TestE2E_PageName`: the page title and footer say handcar.
- [ ] The landing page renders at 390 px and 1280 px in a chromedp check.

## Constraints

- No user step after `prereview --update`, `brew upgrade` or `scoop update`.
- Shim and notice output goes to stderr. stdout carries `READY`, `STORE` and
  `--json`, which agents parse.
- A user's `.prereview/` and `~/.config/prereview` are never moved or deleted.
- Migration tests run with a temporary `HOME` and isolated `PREREVIEW_*`
  paths. This machine's real settings, CLAUDE.md and release slot are live.
- Release only through `release.sh`, after the user approves.
- The sibling repositories (docs, livetemplate, client) mention prereview only
  in comments and old plans; they are not changed.

## Known gaps

- Homebrew users who trusted only the prereview formula must run
  `brew trust --formula livetemplate/prereview/handcar` once: brew will not
  load a formula it was not told to trust (found by CI, 2026-12-14).
- `~/.config/prereview` stays the library when it exists, so on such machines
  the folder keeps the old name for good.
- Scoop and Homebrew users who pinned `prereview` are moved only if A3 and A4
  hold. Otherwise the fallback is a one-line upgrade note in the release.

## Enumerations

Variables handcar reads (each under `HANDCAR_` first):
`LIBRARY_DIR`, `HOME`, `UI_PREFS_PATH`, `PROMPTS_DIR`, `SHORTCUTS_DIR`,
`CHECKS_DIR`, `QUIZZES_DIR`, `EXPLAIN_DIR`, `SCAN_HOME`, `AGENT_HEARTBEAT`,
`AGENT_STALE`, `AGENT_STALL_AFTER`, `EDIT_SETTLE`, `EDIT_HOLD`, `AGENT_IDLE`,
`EDIT_CHECKS_QUIET`, `REVIEWER_EDIT_QUIET`, `PUBLIC_URL`, `AUTO_UPDATE`,
`NO_UPDATE`, `UPDATED`, `ASK`, `EXEC_POLL`, `EXEC_NO_PAGE`, `EXEC_NO_OPEN`,
`EXEC_CLAUDE`, and in `install.sh`, `VERSION`, `INSTALL_DIR`.

Variables handcar sets, under both prefixes: `BRANCH`, `COMMIT`, `TITLE`,
`BODY_FILE`, `TICKET_URL`, `TICKET_STATE`, `CSV`.

Old markers recognised on migration: `prereview check --hook`,
`prereview check --ask-hook`, region ids `prereview-hook` and
`prereview-ask-hook`, `<!-- prereview:learned-skills -->`, skill folders
`skills/prereview`, `commands/prereview.toml`, `commands/prereview.md`,
`rules/prereview.mdc`, `aider/prereview-aider.sh`.

Defaults: old-name archives for two minor releases (decision 13).

## Phases

### Phase 1 — compatibility and code rename

- **Audit:** recount the surfaces with `git grep`; confirm no new
  `PREREVIEW_` read landed since this plan.
- **Implementation:** decisions 1–3, 6–10, 12, 16–18.
- **Acceptance:** `/simplify`; the tests named above for those decisions;
  `go test -run 'TestTemplate.*Golden' -update-render .` and read the diff.
- **Learn:** a bulk text rename also rewrites compatibility code that names the
  old form on purpose (hook markers, test seeds, fixture keys); each needed a
  hand fix. `\nprereview` in a format string escapes a word-boundary regex.

### Phase 2 — packaging and the updater

- **Audit:** A1, A3, A4, A5 against a scratch repository.
- **Implementation:** decisions 11, 13–15; CI and release jobs.
- **Acceptance:** `/simplify`; `TestCheckForUpdate_FollowsRename`; the CI
  brew, scoop and install.sh jobs pass under both names.
- **Learn:** the PR's CI install test runs the PR's `install.sh` against the
  latest published release, which has only `prereview_` archives, so
  `install.sh` falls back to them. That also keeps older tags installable.

### Phase 3 — docs, icon, landing page

- **Audit:** which GIFs show the name; the README's first screen.
- **Implementation:** decision 19; the README intro rewritten around the
  loop; GIFs re-recorded; the icon from `mockups/handcar/`.
- **Acceptance:** `/simplify`; `prereview check` on every changed doc; the
  landing-page chromedp check.
- **Learn:** —

### Phase 4 — release and repository rename

- **Audit:** the trademark search is done (decision 5); A2.
- **Implementation:** merge, `release.sh`, rename the repository, switch
  Pages on, update the About box (decision 20).
- **Acceptance:** `prereview --update` on an old release binary ends with
  `handcar --version` working; a fresh `install.sh` and `brew install` work.
- **Learn:** —

## Risks

| Risk | Severity | Action |
|---|---|---|
| A script or CI step calling `prereview` breaks once the old archives stop | medium | The notice names the new command on every run for two releases |
| Comments split if both `.prereview/` and `.handcar/` exist | medium | `.handcar/` wins and the tool says so once |
| Search results for "handcar" are mixed (FORCE-RISCV, small projects) | low | None; none is an agent tool |

## Appendix A: alternatives

1. Keep "prereview" as the review page's name: rejected by the user.
2. Bare `handcar` prints help: every existing call and skill would break.
5. Block all work on the trademark search: code work loses nothing by starting.
6. A separate shim binary: two binaries to build, sign and ship for no gain.
8. Move `.prereview/` to `.handcar/`: a user's `comments.csv` is never moved
   without asking.
11. Old binaries find nothing and print a manual step: breaks the "no user
    step" constraint.
14. A deprecated `prereview` formula depending on `handcar`: two formulas to
    keep, and `formula_renames.json` is the mechanism Homebrew provides.
15. Freeze `prereview.json` at the last old release: Scoop users would stop
    getting updates. A shim alias: goreleaser's Scoop manifest has no way to
    write one.
17. Keep internal names: the page source and cookies would still say
    prereview, against decision 1.
19. A docs-site generator: a build step for one page.
20. Rename the repository at the release: GitHub redirects make an earlier
    rename safe, and CI needs the new name before the PR can pass.

## Appendix B: the design drafts

Drafts in `mockups/handcar/`: the icon (`icon.svg` and its tiles and
mono cut), the icon sheet, and the landing-page hero in light and dark. At 16 px
the two handles are barely visible, so the favicon may need a simpler cut.

![Handcar icon sheet](mockups/handcar/icon-sheet.png)

![Landing-page hero, light](mockups/handcar/hero-light.png)
