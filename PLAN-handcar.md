# Plan: rename prereview to handcar

Moved out of [`PLAN-exec.md`](PLAN-exec.md) unchanged, so each plan covers one
milestone. The rename follows from `exec` ([#310](https://github.com/livetemplate/prereview/issues/310)):
with `exec`, the tool no longer only reviews; it runs the whole build-and-review
loop, and the name should say so.

Status: design only. Nothing here is built.

## Rename: prereview becomes handcar

A handcar is the rail cart that two people drive by pumping one lever in turns.
That is the loop `exec` creates: the agent builds, the reviewer reviews, and
they take turns until the change ships. "prereview" names only the second half.

### Positioning

- **Tagline:** Your agent builds. You review. Take turns until it ships.
- **One line:** `handcar` takes a prompt or an issue link and drives your coding
  agent to a merged pull request, stopping only where your judgment is needed.
- **What stays the core:** the review page. Every judgment point in the
  lifecycle is a review session, and the README, the landing page and the icon
  lead with it. The existing review features keep their names (comments,
  suggestions, questions, checks, the learning loop).
- **What stays true:** local, no API key, no model call from the tool itself.

### Design artifacts

Drafts, in `mockups/handcar/`. Static, not shipped; they use the shipped
Solarized tokens and the bundled Geist and JetBrains Mono fonts.

| File | What it is |
|---|---|
| [`icon.svg`](mockups/handcar/icon.svg), [`icon-on-dark.svg`](mockups/handcar/icon-on-dark.svg) | The mark: a side-on handcar with two handles on one lever, blue for the agent and orange for the reviewer's mark |
| [`icon-tile-light.svg`](mockups/handcar/icon-tile-light.svg), [`icon-tile-dark.svg`](mockups/handcar/icon-tile-dark.svg), [`icon-tile-mark.svg`](mockups/handcar/icon-tile-mark.svg) | App-icon tiles |
| [`icon-mono.svg`](mockups/handcar/icon-mono.svg) | One colour, takes `currentColor` |
| [`icon-sheet.html`](mockups/handcar/icon-sheet.html) | Tiles, size ramp from 96 px to 16 px, and the wordmark |
| [`hero-light.html`](mockups/handcar/hero-light.html), [`hero-dark.html`](mockups/handcar/hero-dark.html) | Landing-page hero. The hero image is the review page: a diff, the reviewer's queued comment, the agent's reply, and the hand-off and approve buttons |

![Handcar icon sheet](mockups/handcar/icon-sheet.png)

![Landing-page hero, light](mockups/handcar/hero-light.png)

![Landing-page hero, dark](mockups/handcar/hero-dark.png)

The agent's reply, the goal line in the hero's footer and the example prompt
are sample copy. At 16 px the two handles are barely visible; the favicon may
need a simplified cut.

### Landing page

The project gets a landing page on GitHub Pages. Today the README is the only
front door, and it opens as a review tool; the landing page opens on the loop.

- **Address:** `https://livetemplate.github.io/handcar/` once the repository is
  renamed. A custom domain is optional and waits on the domain choice.
- **Source:** a new `site/` folder in this repository: plain HTML and CSS, no
  build step and no JavaScript framework. `docs/` stays as it is, because the
  README and the agent-setup link point into it.
- **Deploy:** a `pages.yml` workflow publishes `site/` on every push to `main`
  that touches it. Pages has to be switched on once in the repository settings,
  with GitHub Actions as the source.
- **Look:** the shipped Solarized tokens and bundled fonts, light and dark by
  `prefers-color-scheme`. It starts from `mockups/handcar/hero-light.html`.

| # | Section | Content | Source |
|---|---|---|---|
| 1 | Hero | Tagline, one paragraph, the `handcar exec` line, and the review page as the image | The hero mockup |
| 2 | How it works | The five stops (prompt, goal, build, review, merge), marked by who acts | The lifecycle table in `PLAN-exec.md` |
| 3 | The review page | Four or five features, each with its GIF: comment on a line, threads, suggestions, questions, versions | README "A tour" and the GIFs in `docs/` |
| 4 | Where you are called in | The judgment points and what a notification looks like | "Lifecycle" and "Later milestones" in `PLAN-exec.md` |
| 5 | Works with your agent | The agent table, saying honestly which run the full loop | "Appendix: what the agents' docs say" in `PLAN-exec.md` |
| 6 | What it is not | Local, no API key, no model call of its own, no chat gateway | "Out of scope" in `PLAN-exec.md` |
| 7 | Install | The one-line install, Homebrew, Scoop, and the agent-setup prompt | README "Get started" |
| 8 | Footer | GitHub, docs, licence, livetemplate | |

Rules for the page:

- It shows nothing that is not built. Until `exec` ships, sections 1, 2 and 4
  are held back and the page leads with the review page.
- The hero image becomes a real screenshot once the review page carries the new
  name; the mockup's sample diff and comments are placeholders until then.
- The README stays the reference. Its intro is rewritten to match the page, and
  it links to the page from its first screen.
- The repository's About box gets the page's address and the tagline.

### Name check (December 2026)

- No AI or developer product named Handcar was found in web search.
- The name is free on Homebrew, Scoop, npm, PyPI, RubyGems, crates.io and the
  Go module index.
- The GitHub account `handcar` is taken, so the repository stays under
  `livetemplate/` as `livetemplate/handcar`.
- `handcar.com`, `handcar.co` and `handcar.app` are in use by unrelated
  businesses. Other endings did not resolve; none has been checked with a
  registrar.
- No trademark search has been done. It is a blocker for the public rename.

### What changes

The name appears about 3,200 times in about 480 files. Most are mechanical; the
rows below are the ones that users, agents or packagers depend on.

| Surface | Today | After | Compatibility |
|---|---|---|---|
| Binary | `prereview` | `handcar` | Ship a `prereview` shim for two minor releases that runs `handcar` and prints one line naming the new command |
| Review command | bare `prereview [target]` | `handcar review [target]`; bare `handcar [target]` keeps working | See open decision 4 |
| Repository and Go module | `github.com/livetemplate/prereview` | `github.com/livetemplate/handcar` | GitHub redirects the old repository URL; `go install` of the old path keeps resolving to the last pre-rename tag |
| Install script | `raw.githubusercontent.com/livetemplate/prereview/main/install.sh` | same path under `handcar` | Verify the raw URL redirects after the repository rename; if not, keep a stub repository |
| Homebrew | `Formula/prereview.rb`, tap `livetemplate/prereview` | `Formula/handcar.rb`, tap `livetemplate/handcar` | Keep `prereview.rb` as a deprecated formula that depends on `handcar` |
| Scoop | `bucket/prereview.json` | `bucket/handcar.json` | Keep the old manifest pointing at the last pre-rename release, with a deprecation note |
| Release archives | `prereview_<version>_<os>_<arch>` | `handcar_<version>_<os>_<arch>` | The self-updater in old binaries must still find an asset; publish both names for the first renamed release |
| Environment variables | `PREREVIEW_*` (`_HOME`, `_LIBRARY_DIR`, `_CHECKS_DIR`, `_PROMPTS_DIR`, `_PUBLIC_URL`, `_AUTO_UPDATE`, `_NO_UPDATE`, `_INSTALL_DIR`, `_UI_PREFS_PATH`, `_EDIT_SETTLE`, `_EDIT_HOLD`, `_SCAN_HOME`) | `HANDCAR_*` | Read the old name when the new one is unset |
| Store directory | `.prereview/` in the reviewed repository | `.handcar/` | Use an existing `.prereview/` when `.handcar/` is absent; never move a user's `comments.csv` without being asked. Both names stay excluded from diffs |
| Repository config | `.prereview.yml` | `.handcar.yml` | Read the old file when the new one is absent |
| Agent skill | installed as `skills/prereview` for each client in `clientTargets()` | `skills/handcar` | Installing the new skill removes the old one; the startup sync does the same. An agent holding the old skill calls `prereview`, which the shim serves |
| Agent setup doc | `docs/agent-setup.md` tells an agent to "set up prereview" | "set up handcar" | The old raw URL is covered by the repository redirect |
| Page title and footer | `prereview · <repo>`, `prereview vX · built with livetemplate` | `handcar …` | A content change: regenerate the render goldens and the template signature, and read the diff (`CLAUDE.md`) |
| Docs, README, GIFs | "prereview" throughout | "handcar"; README intro rewritten around the loop | Re-record the GIFs where the name is on screen |

Left alone in the first pass, because nothing outside the repository sees
them: the `"prereview"` template entry name, `prereview.css`, the
`PrereviewState` type, test and golden file names. They can follow in a
separate, purely internal change.

### Order of work

1. Trademark search and domain choice. Stop here if either fails.
2. Compatibility first, under the old name: `HANDCAR_*` variables, `.handcar/`
   and `.handcar.yml` accepted alongside the old ones. Release it.
3. Rename the binary, module, formula, bucket, skill and docs in one change,
   with the shim and the deprecated packages. Rename the GitHub repository in
   the same hour as the release, so no install path is broken in between.
4. New README intro and icon, and the landing page on GitHub Pages.
5. Two minor releases later, remove the shim and the old-name fallbacks that
   cost anything to keep. The `.prereview/` fallback stays.

`exec` ships under the new name. Phase 1 of `PLAN-exec.md` can be built before step 3 lands,
but it is not announced or documented as `prereview exec`.

## Progress tracker

### Phase 0 — rename to handcar
- [ ] Trademark search; pick and register a domain
- [ ] `HANDCAR_*` variables with `PREREVIEW_*` fallback
- [ ] `.handcar/` and `.handcar.yml` with fallback to the old names
- [ ] Binary, Go module, repository, Homebrew formula, Scoop manifest, release archive names
- [ ] `prereview` shim and deprecated packages
- [ ] Skill renamed for every client; old skill removed on install and on sync
- [ ] `handcar review` verb
- [ ] Title, footer, README, docs; goldens and signature regenerated
- [ ] Icon and re-recorded GIFs
- [ ] Landing page: `site/`, the `pages.yml` workflow, Pages switched on, About box updated

## Risks

- **The rename breaks installs that nobody is watching.** A cron job, a CI step
  or an agent skill that calls `prereview` keeps working only while the shim
  ships. The shim's notice goes to stderr so it cannot corrupt `--json` output
  or the `READY`/`STORE` lines an agent parses.
- **Two store directories in one repository.** If both `.prereview/` and
  `.handcar/` exist, comments could split between them. The rule is fixed:
  `.handcar/` wins when present, and the tool says so once.
- **The name is common in one other field.** "Handcar" is also a component of
  the FORCE-RISCV simulator and a few small GitHub projects. None is an agent
  tool, but search results will be mixed at first.

## Open decisions

4. **The bare command.** `prereview [target]` opens a review today. Either bare
   `handcar [target]` keeps doing that for good, or it prints help and
   `handcar review` becomes the only way in. Keeping it is the smaller break.
5. **Whether "prereview" survives as a word.** It could remain the name of the
   review page inside handcar ("the prereview"), or be dropped entirely.
6. **Rename timing.** Before Phase 1 ships, as written here, or after `exec`
   has proved itself under the old name.
7. **Landing page domain.** `livetemplate.github.io/handcar/` costs nothing and
   needs no decision. A custom domain reads better but depends on which
   `handcar` domain can be registered.
