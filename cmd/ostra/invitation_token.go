package main

import (
	"regexp"
	"slices"
	"strings"
)

// An invitation token is base64.URLEncoding of 32 random bytes: 43 characters
// and one "=". That alphabet has "-", so a token can start with one (or two),
// and pflag would read it as flags.
var dashInvitationToken = regexp.MustCompile(`^-[A-Za-z0-9_-]{42}=$`)

// argMark is put in front of such a token so pflag sees a positional argument.
// An argument given to a process cannot hold a NUL, so it cannot clash with one.
const argMark = "\x00"

// markInvitationTokens marks the dash tokens that follow `tenants invitations
// show` or `accept`. It changes nothing else: every other argument, a mistyped
// flag included, is parsed as before. The commands read their token with
// invitationToken.
func markInvitationTokens(args []string) []string {
	for i, a := range args {
		if a == "--" {
			break
		}
		if a != "show" && a != "accept" {
			continue
		}
		cmd, _, err := rootCmd.Find(args[:i+1])
		if err != nil || (cmd != tenantsInvitationsShowCmd && cmd != tenantsInvitationsAcceptCmd) {
			continue
		}
		out := slices.Clone(args)
		for j := i + 1; j < len(out) && out[j] != "--"; j++ {
			if dashInvitationToken.MatchString(out[j]) {
				out[j] = argMark + out[j]
			}
		}
		return out
	}
	return args
}

// invitationToken returns the token of show and accept as the user gave it.
func invitationToken(arg string) string {
	return strings.TrimPrefix(arg, argMark)
}
