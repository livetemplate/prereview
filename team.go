package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/livetemplate/prereview/internal/netaddr"
	"github.com/livetemplate/prereview/internal/review"
)

// teamOptions are the flags that shape a team review (W1 D1). A review is a
// team of 1 until its repo lists members in .prereview-team/people.yml, or
// --identity names a trust kind.
type teamOptions struct {
	identity string // --identity <kind>[:<header>]
	solo     bool   // --solo: a team of 1, whatever the repo says
	owner    string // --owner, else the login in your settings.yml (D16)
	// mine are your identities from settings.yml: in a team review a request
	// named with one is you, the owner.
	mine []string
	// settingsPath is your settings.yml, named in the startup notes.
	settingsPath string
}

// withOwnSettings fills the owner and your identities from your settings.yml.
// --owner overrides the login for one launch. A malformed file is reported and
// read as empty: a missing login costs learning, never the launch.
func (o teamOptions) withOwnSettings(path string) (teamOptions, string) {
	o.settingsPath = path
	s, _, err := review.LoadOwnSettings(path)
	if o.owner == "" {
		o.owner = s.Login
	}
	o.mine = s.Identities
	if err != nil {
		return o, "prereview: your settings can't be read, so no login or identities apply: " + err.Error()
	}
	return o, ""
}

// check refuses what resolveTeam can't see: --solo against --identity, and
// --external, whose live-only form never reaches resolveTeam. It also refuses
// an --identity no kind can honour before anything starts.
func (o teamOptions) check(external string) error {
	if o.identity == "" {
		return nil
	}
	switch {
	case o.solo:
		return errors.New("--solo and --identity contradict: --solo keeps the review to you")
	case external != "":
		return errors.New("--identity can't annotate a live site yet: drop --external")
	}
	_, err := review.ParseIdentityFlag(o.identity).Build(false, nil)
	return err
}

// team is what resolveTeam decided. people is nil for a team of 1; note, when
// set, is the line the host reads on stderr either way.
type team struct {
	people *review.People
	bind   string
	note   string
}

// resolveTeam decides between a team of 1 and a team review, and how the team
// review names and admits people. noGit reviews have no team files. tsIP is
// this host's tailnet IP, or "". whois names a tailnet peer (netaddr.Whois).
// publicURL is --public-url: a proxy in front of prereview.
//
// Anything wrong with a team from --identity stops the launch. Anything wrong
// with a team from the repo starts a team of 1 and says why: the host didn't
// ask for a team on the command line, and a bare launch must keep working.
func resolveTeam(whois func(ip string) (string, error), repo string, noGit bool, o teamOptions, explicitHost bool, external, publicURL, tsIP string) (team, error) {
	if o.solo {
		return team{}, nil
	}
	fromFlag := o.identity != ""
	solo := func(why string) (team, error) {
		if fromFlag {
			return team{}, errors.New(why)
		}
		return team{note: "prereview: a team of 1: " + why}, nil
	}

	var t review.Team
	var logins map[string]string
	if !noGit {
		t = review.OpenTeam(repo)
		var err error
		if logins, err = t.People(); err != nil {
			return solo(err.Error())
		}
	}
	if !fromFlag && len(logins) == 0 {
		return team{}, nil
	}

	setting, source := review.ParseIdentityFlag(o.identity), "--identity"
	if !fromFlag {
		settings, err := t.Settings()
		if err != nil {
			return solo(err.Error())
		}
		if settings.Identity.Kind == "" {
			return solo(fmt.Sprintf("%s lists %d members, but %s names no identity kind (%s)", review.PeopleFile, len(logins), review.TeamSettingsFile, strings.Join(review.KnownKinds, " or ")))
		}
		setting, source = settings.Identity, review.TeamSettingsFile
	}
	kind, err := setting.Build(!fromFlag, whois)
	if err != nil {
		return solo(err.Error())
	}
	switch {
	case explicitHost:
		return solo("a team review binds where its trust kind is safe, so it can't take --host")
	case external != "":
		return solo("a team review can't annotate a live site yet, so it can't take --external")
	}

	// hostRaw is how the kind names this host, when it can know: the network
	// kind asks tailscaled about this host's own address.
	var hostRaw string

	// Each kind is safe on exactly one bind (D3).
	bind := "127.0.0.1"
	if kind.Bind() == review.BindTailnet {
		if tsIP == "" {
			return solo(fmt.Sprintf("identity kind %s needs this host on a tailnet, and it has no tailnet IP", kind.Name()))
		}
		bind = tsIP
	}
	if kind.Name() == review.KindNetwork {
		// network names the peer from its address, and behind a proxy every
		// request comes from the proxy: everyone would get in as whoever runs it.
		if publicURL != "" {
			return solo("identity kind network names people by their address, which a proxy hides, so it can't take --public-url")
		}
		// Ask about this host once now: a missing CLI or a stopped tailscaled
		// fails here, not as a 403 on every page load. A tagged host has no
		// user, and that answer is fine.
		var err error
		if hostRaw, err = whois(tsIP); err != nil && !errors.Is(err, netaddr.ErrNoUser) {
			return solo(fmt.Sprintf("identity kind network can't ask tailscaled who people are: %v", err))
		}
	}

	who := "anyone it names may join, since no " + review.PeopleFile + " lists members"
	if len(logins) > 0 {
		who = fmt.Sprintf("%d members, from %s", len(logins), review.PeopleFile)
	}
	people := review.NewPeople(kind, o.owner, logins, o.mine)
	owner := o.owner
	if owner == "" {
		owner = "not set, so no comment here teaches your personal profile (set login in " + o.settingsPath + ")"
	}
	note := fmt.Sprintf("prereview: team review: people are named by %s (%s, from %s); %s; bound to %s; owner %s",
		kind.Describe(), kind.Name(), source, who, bind, owner)
	if warn := hostWarning(people, logins, hostRaw, o); warn != "" {
		note += "\nprereview: warning: " + warn
	}
	return team{people: people, bind: bind, note: note}, nil
}

// hostWarning says when the host won't come in as the owner (P4 audit): the
// host is named like everyone else, so an identity nothing maps to the owner
// gets in as a teammate or gets 403. hostRaw is this host's name when the kind
// can know it; otherwise the check is that something maps to the owner at all.
func hostWarning(people *review.People, logins map[string]string, hostRaw string, o teamOptions) string {
	if o.owner == "" {
		return ""
	}
	fix := "add it to identities in " + o.settingsPath
	if hostRaw != "" {
		switch got := people.Login(hostRaw); {
		case got == o.owner:
			return ""
		case got == "":
			return fmt.Sprintf("this host is named %s, which gets 403 here: %s", hostRaw, fix)
		default:
			return fmt.Sprintf("this host is named %s, which comes in as %s, not as the owner %s: %s", hostRaw, got, o.owner, fix)
		}
	}
	if len(o.mine) > 0 {
		return ""
	}
	for _, login := range logins {
		if strings.EqualFold(login, o.owner) {
			return ""
		}
	}
	return fmt.Sprintf("nothing names you as the owner %s, so your browser comes in as a teammate or gets 403: add the name you sign in as to identities in %s", o.owner, o.settingsPath)
}
