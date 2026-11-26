package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/livetemplate/prereview/internal/review"
)

// sharedOptions are the flags for a review several people open at once
// (--shared): each person is named by a header their team's proxy sets.
type sharedOptions struct {
	shared     bool   // --shared
	userHeader string // --user-header: the header, overriding the team settings
	owner      string // --owner: the host's platform login
}

// on reports whether people are turned on: --user-header implies --shared.
func (o sharedOptions) on() bool { return o.shared || o.userHeader != "" }

// sharedBindHost is the only address a shared session binds: the proxy runs on
// this machine, so a request that reaches prereview any other way can't be
// trusted to carry an honest identity header.
const sharedBindHost = "127.0.0.1"

// check refuses flag combinations a shared session can't honour, before
// anything is started.
func (o sharedOptions) check(explicitHost bool, external string) error {
	if !o.on() {
		return nil
	}
	if explicitHost {
		return errors.New("--shared binds only to loopback, where your team's proxy reaches it, so it can't take --host")
	}
	if external != "" {
		return errors.New("--shared can't annotate a live site yet: drop --external")
	}
	if o.owner == "" {
		return errors.New("--shared needs --owner <your platform login>: only your own comments teach your personal taste profile")
	}
	return nil
}

// resolvePeople builds the identity config for repo: the header from
// --user-header, else from the team settings on the default branch, and the
// login map from people.yml. source says where the header came from.
func resolvePeople(repo string, o sharedOptions) (people *review.People, source string, err error) {
	team := review.OpenTeam(repo)
	header, source := o.userHeader, "--user-header"
	if header == "" {
		settings, err := team.Settings()
		if err != nil {
			return nil, "", err
		}
		if settings.IdentityHeader == "" {
			return nil, "", fmt.Errorf("--shared needs the header your team's proxy names people with: set identity_header in %s on the default branch, or pass --user-header", review.TeamSettingsFile)
		}
		if !slices.ContainsFunc(review.KnownIdentityHeaders, func(h string) bool { return strings.EqualFold(h, settings.IdentityHeader) }) {
			return nil, "", fmt.Errorf("%s names identity_header %q, which isn't a header prereview knows a proxy to overwrite (%s). If your proxy sets and overwrites it, pass --user-header %s", review.TeamSettingsFile, settings.IdentityHeader, strings.Join(review.KnownIdentityHeaders, ", "), settings.IdentityHeader)
		}
		header, source = settings.IdentityHeader, review.TeamSettingsFile
	}
	logins, err := team.People()
	if err != nil {
		return nil, "", err
	}
	return review.NewPeople(header, o.owner, logins), source, nil
}

// reportPeople prints the trust a shared session runs on, so the host can check
// the header is the one their proxy overwrites.
func reportPeople(w io.Writer, p *review.People, source string) {
	fmt.Fprintf(w, "prereview: shared review: people are named by the %s header (from %s); host %s\n", p.Header, source, p.Owner)
}
