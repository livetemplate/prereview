# Installing handcar

handcar is one Go binary with everything embedded. A review of a folder of
documents needs nothing else. A diff, or a run from a prompt to a pull request,
needs `git` on your `$PATH`.

If you use Claude Code, the plugin is the shortest way: see
[The Claude Code plugin](#the-claude-code-plugin). Otherwise install the binary
one of these ways, then install the integration for your agent.

```bash
# Quick install (macOS / Linux): downloads the latest release, checksum-verified
curl -fsSL https://raw.githubusercontent.com/livetemplate/handcar/main/install.sh | sh
```

```bash
# Homebrew (macOS / Linux)
brew tap livetemplate/handcar https://github.com/livetemplate/handcar
brew trust --formula livetemplate/handcar/handcar   # once: brew asks you to trust third-party taps
brew install livetemplate/handcar/handcar
```

```powershell
# Windows: downloads the latest release, checksum-verified. No admin rights,
# no questions, no package manager.
irm https://raw.githubusercontent.com/livetemplate/handcar/main/install.ps1 | iex
```

```powershell
# Windows (Scoop)
scoop bucket add handcar https://github.com/livetemplate/handcar
scoop install handcar/handcar
```

```bash
# Go toolchain
go install github.com/livetemplate/handcar@latest
```

Both install scripts take the same settings, as environment variables:

| Setting | What it does |
|---|---|
| `HANDCAR_INSTALL_DIR` | Install into this folder. |
| `HANDCAR_VERSION` | Install this release, for example `v0.46.1`. Leave it out for the latest. |
| `HANDCAR_BASE_URL` | Download the archive and `checksums.txt` from this address or local folder, for a team that mirrors releases. |

On Windows, `install.ps1` installs to `%LOCALAPPDATA%\Programs\handcar` and adds
that folder to your own `PATH`. It changes nothing else, and nothing that
belongs to the whole machine. In Git Bash, `install.sh` works too.

For what handcar reads, writes, connects to and runs, see
[security.md](security.md).

## Your agent's integration

The binary carries the integration for every supported agent:

```bash
handcar --install-skill                         # pick agents from a menu
handcar --install-skill --client=claude         # Claude Code → ~/.claude/skills/handcar/
handcar --install-skill --client=codex,gemini   # several at once
```

The menu offers Claude Code, Codex, Gemini, opencode, aider and cursor-agent.
Then start a review from your agent: in Claude Code, `/handcar` or "review my
changes" (if it reports an unknown skill, run `/reload`). Each agent's files are
refreshed to match the binary on the next run after an upgrade, so you never run
`--install-skill` again to keep them current. A file you edited is left alone,
and handcar says so. Per-agent paths and caveats are in
[integrations.md](integrations.md#keeping-the-integration-current).

To check the integration into a project instead, copy it from a clone:

```bash
mkdir -p .claude/skills/handcar
cp skill/SKILL.md .claude/skills/handcar/SKILL.md
```

The file name must be `SKILL.md`, in capitals: a lowercase `skill.md` is ignored.
`skill/reference.md` (the CSV schema and file layout) is worth copying alongside.

## The Claude Code plugin

In Claude Code, in the terminal or in the desktop app, type these two lines:

```text
/plugin marketplace add livetemplate/handcar
/plugin install handcar@handcar
```

The plugin holds the skill and a small launcher. The first time your agent runs
handcar, the launcher downloads the release the plugin names, checks its
checksum and keeps it under `~/.local/share/handcar/plugin/`
(`%LOCALAPPDATA%\handcar\plugin\` on Windows). You install nothing else.

If handcar is already installed on your `PATH`, that copy runs and the launcher
downloads nothing. The plugin updates when you run `/plugin update handcar@handcar`.

## Behind a corporate proxy

If the Go module proxy is blocked, try these in order:

1. the default (`proxy.golang.org`);
2. `GOPROXY=direct GOSUMDB=off go install …@latest`, which still needs every
   dependency's host;
3. an internal `GOPROXY=…`;
4. fully offline: the quick-install script or Homebrew, which download one
   prebuilt binary and fetch no modules.

## Upgrading

`brew upgrade handcar`, `scoop update handcar`, re-run the install script, or
`handcar --update`. handcar makes no network calls unless you ask. Set
`HANDCAR_AUTO_UPDATE=1` to have curl and `go install` binaries check for a new
release when they start (at most hourly).

### From prereview

handcar was called prereview up to v0.44. Each way of installing moves you
across:

| You installed with | What happens |
|---|---|
| The install script, or a downloaded binary | `prereview --update` installs the new version, and its next run puts a `handcar` beside it |
| Homebrew | `brew upgrade` replaces the prereview formula with handcar. If brew refuses to load `handcar` from an untrusted tap, run `brew trust --formula livetemplate/prereview/handcar` once, then `brew upgrade` again |
| Scoop | `scoop update prereview` keeps working; run `scoop install handcar` to get the new name |
| `go install` | Run `go install github.com/livetemplate/handcar@latest` |

The `prereview` command keeps working and prints the new name. An existing
`.prereview/` folder, `.prereview.yml`, `~/.config/prereview` library and
`PREREVIEW_` variables are used as they are, and the agent integrations move to
the new names on the next run.

## Uninstalling

`brew uninstall handcar`, `scoop uninstall handcar`, `handcar --uninstall`
(it hands over to brew or scoop when one of them installed it), or
`rm "$(go env GOPATH)/bin/handcar"`. Your reviews' `.handcar/` folders are
never touched.

Uninstalling removes only the binary. These stay until you delete them:

- each agent's integration, such as `~/.claude/skills/handcar/`;
- the skills handcar generated from your learnings: `learned-*` folders in each
  agent's skills directory;
- the block between `<!-- handcar:learned-skills -->` markers in
  `~/.claude/CLAUDE.md`, `~/.codex/AGENTS.md`, `~/.gemini/GEMINI.md` and
  opencode's `~/.config/opencode/AGENTS.md`;
- the `handcar check --hook` entry under `hooks.PostToolUse` in
  `~/.claude/settings.json` (the file before handcar changed it is
  `settings.json.handcar-bak`);
- the library folder: your learnings, checks, shortcuts and prompts, in
  `~/.config/handcar` on Linux and `~/Library/Application Support/handcar` on
  macOS;
- the update-check cache.

To remove the agent blocks and the hook while keeping handcar, turn off **Tell
agents to use these skills** on Library → Skills.
