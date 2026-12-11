package execrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/livetemplate/prereview/internal/review"
)

// The first time a run sends from a repository whose host is not kept, the
// plan's agent finds out what the team uses for its git host and proposes an
// adapter in the plan's "Git host" part. The goal and plan page asks, with
// that proposal recommended, and the answer is kept per repository.

const (
	hostSection = "Git host"
	hostQ       = besideQuestion + "host-"
	hostAsPlan  = "As the plan proposes"
	hostByGH    = "GitHub through gh"
	hostByNone  = "No host: git only"
)

// hostContractDoc is the adapter program's contract, for the plan's agent.
const hostContractDoc = `  - The request is the one argument; its input is JSON on stdin; the answer
    is JSON on stdout, with exit 0. Anything else stops the run.
  - hosts {"remote"} -> {"hosts": bool}
  - open {"branch", "title", "body"} -> {"url"}, the same url when the branch
    has one already. It runs in the worktree: read the remote and base there.
  - read {"url"} -> {"state": "open"|"merged"|"closed", "head": the commit it
    holds, "items": [{"key", "author", "bot": bool, "body", "path", "line"}],
    "failing": [names of failed checks], "pending": bool}. key changes when a
    comment is edited; bot is the host's own mark, never a guess from a name.
  - comment {"url", "body"} -> {"key"}
  - edit {"url", "title", "body"} -> {}
  - merge {"url", "head", "subject"} -> {}; refuse when it no longer holds head
  - rerun {"head"} -> {}, or {"unsupported": true}
  - No other fields in an answer.`

// hostResearch is "yes" when the plan must find the git host of a
// repository whose host is not kept.
func (d Deps) hostResearch(ctx context.Context, r *Run) string {
	if !r.M5 || d.Library == "" {
		return ""
	}
	if r.Workspace != "" && r.Dir() == "" {
		return "yes"
	}
	if d.hostKept(loadRepoSettings(d.Library)[repoKey(ctx, r.Repo)].Host) {
		return ""
	}
	return "yes"
}

// hostKept reports whether host is a kept host still fit to use: a program
// counts only while its approved text is in the library unchanged.
func (d Deps) hostKept(host string) bool {
	hash, isProgram := strings.CutPrefix(host, hostProgramPrefix)
	if !isProgram {
		return host != ""
	}
	text, err := os.ReadFile(filepath.Join(d.Library, hostsDir, hash))
	sum := sha256.Sum256(text)
	return err == nil && hex.EncodeToString(sum[:]) == hash
}

// hostProposal is what the plan's "Git host" part proposes for a repository.
type hostProposal struct {
	Kind, Program, Evidence string
}

var (
	anyFenceRE = regexp.MustCompile("(?s)```[A-Za-z0-9_+-]*\\n(.*?)\\n```")
	kindRE     = regexp.MustCompile(`(?i)^\s*kind:\s*\x60?([a-z]+)\x60?`)
)

// planHostProposals is the plan's "Git host" part, by repository name (""
// for a run of one with no name heading).
func planHostProposals(plan string) map[string]hostProposal {
	out := map[string]hostProposal{}
	name := ""
	var block strings.Builder
	flush := func() {
		text := block.String()
		block.Reset()
		var p hostProposal
		var rest []string
		for _, line := range strings.Split(anyFenceRE.ReplaceAllString(text, ""), "\n") {
			if m := kindRE.FindStringSubmatch(line); m != nil && p.Kind == "" {
				p.Kind = strings.ToLower(m[1])
			} else if strings.TrimSpace(line) != "" {
				rest = append(rest, strings.TrimSpace(line))
			}
		}
		if m := anyFenceRE.FindStringSubmatch(text); m != nil {
			p.Program = m[1] + "\n"
		}
		p.Evidence = strings.Join(rest, " ")
		switch {
		case p.Kind == "program" && !strings.HasPrefix(p.Program, "#!"):
		case p.Kind == "gh", p.Kind == "none", p.Kind == "program":
			if _, ok := out[name]; !ok {
				out[name] = p
			}
		}
	}
	for _, line := range planSection(plan, hostSection) {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			flush()
			name = strings.Trim(m[1], "` ")
			continue
		}
		block.WriteString(line + "\n")
	}
	flush()
	return out
}

// hostQuestion asks, for each repository whose host is not kept, which
// adapter serves it: the plan's proposal, gh when it serves the remote, or
// no host. keys and names are by step id.
func (d Deps) hostQuestion(ctx context.Context, r *Run, plan string) (*review.QuestionSet, map[string]string, map[string]string) {
	if !r.M5 || d.Library == "" {
		return nil, nil, nil
	}
	kept := loadRepoSettings(d.Library)
	proposed := planHostProposals(plan)
	keys, names := map[string]string{}, map[string]string{}
	var steps []review.QuestionStep
	var ids []string
	for _, ref := range planRepos(r, plan) {
		key := repoKey(ctx, ref.Dir)
		if d.hostKept(kept[key].Host) {
			continue
		}
		p, ok := proposed[ref.Name]
		if !ok {
			p, ok = proposed[""]
		}
		var opts []review.QuestionOption
		if ok {
			detail := map[string]string{
				"gh":      "The gh CLI. ",
				"program": "The program in the plan's Git host part, exactly as it is written there, run with no shell. ",
				"none":    "No host. ",
			}[p.Kind] + p.Evidence
			opts = append(opts, review.QuestionOption{Label: hostAsPlan, Detail: strings.TrimSpace(detail)})
		}
		if d.Forge != nil && d.Forge.Hosts(key) && p.Kind != "gh" {
			opts = append(opts, review.QuestionOption{Label: hostByGH, Detail: "prereview opens the pull request, watches it and offers the merge."})
		}
		if p.Kind != "none" {
			opts = append(opts, review.QuestionOption{Label: hostByNone, Detail: "The branch is pushed and watched with git; someone else merges it."})
		}
		if len(opts) < 2 {
			continue // nothing to choose between: no host, as with no answer
		}
		step := "host-" + hashBytes([]byte(key))[:12]
		keys[step], names[step] = key, ref.Name
		ids = append(ids, ref.Name)
		rec := 0
		steps = append(steps, review.QuestionStep{ID: step, Header: "Host · " + ref.Name, Recommended: &rec,
			Prompt: "Which adapter serves the git host of " + ref.Name + "? Asked once; the answer is kept.", Options: opts})
		if len(steps) == maxSendSteps {
			break
		}
	}
	if steps == nil {
		return nil, nil, nil
	}
	return &review.QuestionSet{ID: hostQ + hashBytes([]byte(strings.Join(ids, "\n")))[:8], File: approvalFile, NoWork: true, Kind: review.QuestionKindFile, Steps: steps}, keys, names
}

// keepHost keeps each answer for the repository its step asked about. A
// program is taken from plan, the plan as the reviewer approved it.
func (d Deps) keepHost(store string, q *review.QuestionSet, keys, names map[string]string, plan string) error {
	if q == nil {
		return nil
	}
	proposed := planHostProposals(plan)
	hosts := map[string]string{}
	for _, st := range q.Steps {
		picked, _, err := d.Reviews.StepAnswer(store, q.ID, st.ID)
		if err != nil {
			return err
		}
		host := ""
		switch {
		case len(picked) == 0:
		case picked[0] == hostByGH:
			host = hostGH
		case picked[0] == hostByNone:
			host = hostNone
		case picked[0] == hostAsPlan:
			p, ok := proposed[names[st.ID]]
			if !ok {
				p = proposed[""]
			}
			switch p.Kind {
			case "gh":
				host = hostGH
			case "none":
				host = hostNone
			case "program":
				if host, err = keepProgram(d.Library, []byte(p.Program)); err != nil {
					return err
				}
			}
		}
		if host != "" && keys[st.ID] != "" {
			hosts[keys[st.ID]] = host
		}
	}
	if len(hosts) == 0 {
		return nil
	}
	return updateRepoSettings(d.Library, func(kept map[string]RepoSettings) (bool, error) {
		for key, host := range hosts {
			s := kept[key]
			s.Host = host
			kept[key] = s
		}
		return true, nil
	})
}
