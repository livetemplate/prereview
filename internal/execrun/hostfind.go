package execrun

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"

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
  - open {"remote", "branch", "title", "body"} -> {"url"}, the same url when
    the branch has one already. remote is where the branch was pushed. A
    program runs in the worktree and can read the base branch there.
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
	if hash, isProgram := strings.CutPrefix(host, hostProgramPrefix); isProgram {
		_, err := d.program(hash).verify()
		return err == nil
	}
	return host != ""
}

// hostProposal is what the plan's "Git host" part proposes for a repository.
type hostProposal struct {
	Kind, Program, Evidence string
	// Agent is the kept host an agent proposal names (agentHost).
	Agent string
}

// planHostProposals is the plan's "Git host" part, by repository name (""
// for a run of one with no name heading). It is read from the same Markdown
// tree the page shows, and a program is the exact lines of its one fenced
// block. A plan with two such parts, or a repository with two programs,
// proposes nothing.
func planHostProposals(plan string) map[string]hostProposal {
	src := []byte(plan)
	doc := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser().Parse(text.NewReader(src))
	type found struct {
		kinds, servers, readTools, programs, evidence []string
	}
	byName := map[string]*found{}
	level, parts, name := 0, 0, ""
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*ast.Heading); ok {
			title := strings.TrimSpace(string(h.Lines().Value(src)))
			if level > 0 && h.Level > level {
				name = strings.Trim(title, "` ")
				continue
			}
			level, name = 0, ""
			if strings.EqualFold(strings.TrimSuffix(title, ":"), hostSection) {
				level = h.Level
				parts++
			}
			continue
		}
		if level == 0 {
			continue
		}
		f := byName[name]
		if f == nil {
			f = &found{}
			byName[name] = f
		}
		if c, ok := n.(*ast.FencedCodeBlock); ok {
			f.programs = append(f.programs, string(c.Lines().Value(src)))
			continue
		}
		for _, line := range strings.Split(string(n.Lines().Value(src)), "\n") {
			line = strings.TrimSpace(line)
			label, value, _ := strings.Cut(line, ":")
			value = strings.Trim(strings.TrimSpace(value), "`")
			switch strings.ToLower(label) {
			case "kind":
				f.kinds = append(f.kinds, strings.ToLower(value))
			case "server":
				f.servers = append(f.servers, value)
			case "read tools":
				for _, t := range strings.Split(value, ",") {
					f.readTools = append(f.readTools, strings.Trim(strings.TrimSpace(t), "`"))
				}
			default:
				if line != "" {
					f.evidence = append(f.evidence, line)
				}
			}
		}
	}
	out := map[string]hostProposal{}
	if parts != 1 {
		return out
	}
	for name, f := range byName {
		if len(f.kinds) != 1 {
			continue
		}
		p := hostProposal{Kind: f.kinds[0], Evidence: strings.Join(f.evidence, " ")}
		switch p.Kind {
		case "gh", "none":
		case "program":
			if len(f.programs) != 1 || !strings.HasPrefix(f.programs[0], "#!") {
				continue
			}
			p.Program = f.programs[0]
		case "agent":
			if len(f.servers) != 1 {
				continue
			}
			agent := agentHost(f.servers[0], f.readTools)
			if _, _, ok := parseAgentHost(agent); !ok {
				continue
			}
			p.Agent = agent
		default:
			continue
		}
		out[name] = p
	}
	return out
}

// proposalFor is the proposal for the repository name, or the one under no
// name heading.
func proposalFor[T any](m map[string]T, name string) (T, bool) {
	if v, ok := m[name]; ok {
		return v, true
	}
	v, ok := m[""]
	return v, ok
}

// hostAsk is what one step of the host question asked about: the
// repository, and the proposal it showed, pinned by the hash of its program
// or the agent host it names.
type hostAsk struct {
	key, name, kind, pin string
}

// hostQuestion asks, for each repository whose host is not kept, which
// adapter serves it: the plan's proposal, gh when it serves the remote, or
// no host.
func (d Deps) hostQuestion(ctx context.Context, r *Run, plan string) (*review.QuestionSet, map[string]hostAsk) {
	if !r.M5 || d.Library == "" {
		return nil, nil
	}
	kept := loadRepoSettings(d.Library)
	proposed := planHostProposals(plan)
	asks := map[string]hostAsk{}
	var steps []review.QuestionStep
	var ids []string
	for _, ref := range planRepos(r, plan) {
		key := repoKey(ctx, ref.Dir)
		if d.hostKept(kept[key].Host) {
			continue
		}
		p, ok := proposalFor(proposed, ref.Name)
		var opts []review.QuestionOption
		program := ""
		if ok {
			detail := "No host. "
			switch p.Kind {
			case "gh":
				detail = "The gh CLI. "
			case "program":
				program = hashBytes([]byte(p.Program))
				detail = fmt.Sprintf("The program in the plan's Git host part, exactly as it is written there (sha256 %.12s), run with no shell. ", program)
			case "agent":
				if _, err := exec.LookPath("claude"); err != nil {
					ok = false // nothing here can run the agent
				}
				program = p.Agent
				server, tools, _ := parseAgentHost(p.Agent)
				detail = fmt.Sprintf("The agent, through the MCP server %s: one claude call a request, every %s for a read, which may use only %s. Its answers never count as a bot's, and a merge it reports counts once git shows it. ", server, DefaultAgentPoll, strings.Join(tools, ", "))
			}
			if ok {
				opts = append(opts, review.QuestionOption{Label: hostAsPlan, Detail: strings.TrimSpace(detail + p.Evidence)})
			}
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
		// The step names what it showed: another proposal is another question.
		step := "host-" + hashBytes([]byte(key + "\n" + p.Kind + "\n" + program))[:12]
		asks[step] = hostAsk{key: key, name: ref.Name, kind: p.Kind, pin: program}
		ids = append(ids, step)
		rec := 0
		steps = append(steps, review.QuestionStep{ID: step, Header: "Host · " + ref.Name, Recommended: &rec,
			Prompt: "Which adapter serves the git host of " + ref.Name + "? Asked once; the answer is kept.", Options: opts})
		if len(steps) == maxSendSteps {
			break
		}
	}
	if steps == nil {
		return nil, nil
	}
	return &review.QuestionSet{ID: hostQ + hashBytes([]byte(strings.Join(ids, "\n")))[:8], File: approvalFile, NoWork: true, Kind: review.QuestionKindFile, Steps: steps}, asks
}

// keepHost keeps each answer for the repository its step asked about. A
// program is taken from plan, the plan as the reviewer approved it, and kept
// only if it is the one the question showed.
func (d Deps) keepHost(store string, q *review.QuestionSet, asks map[string]hostAsk, plan string) error {
	if q == nil {
		return nil
	}
	proposed := planHostProposals(plan)
	hosts := map[string]string{}
	for _, st := range q.Steps {
		ask := asks[st.ID]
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
			p, _ := proposalFor(proposed, ask.name)
			switch {
			case p.Kind != ask.kind:
				return fmt.Errorf("the approved plan proposes another host for %s than the question showed; the next run asks again", ask.name)
			case p.Kind == "agent":
				if p.Agent != ask.pin {
					return fmt.Errorf("the MCP server or its read tools for %s changed after the question showed them; the next run asks again", ask.name)
				}
				host = p.Agent
			case p.Kind != "program":
				host = p.Kind
			case hashBytes([]byte(p.Program)) != ask.pin:
				return fmt.Errorf("the program for %s changed after the question showed it; the next run asks again", ask.name)
			default:
				if host, err = keepProgram(d.Library, []byte(p.Program)); err != nil {
					return err
				}
			}
		}
		if host != "" && ask.key != "" {
			hosts[ask.key] = host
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
