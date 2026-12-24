package domain

import (
	"slices"
	"strings"
)

// googleSubPrefix keeps people who sign in with Google apart from the subjects of an identity
// provider, of create-user and of service accounts.
const googleSubPrefix = "google:"

// GooglePolicy says who may sign in with Google, which sends no groups. Entries are lower case.
type GooglePolicy struct {
	// Domains are Google Workspace domains whose people may sign in.
	Domains []string
	// Emails are further people who may sign in; Admins may too and are admins.
	Emails []string
	Admins []string
}

// GoogleClaims is a Google sign-in in the terms of the group policy: the login or the admin group
// when the person may enter, no group otherwise, whatever groups the claims carry.
//
// A domain is judged by the hosted domain Google states (hd), never by the ending of the address: a
// personal Google account can carry an address of the company, and outlives the job there. A listed
// address counts for the same reason only when Google itself runs the mailbox (Gmail or a Workspace):
// elsewhere "verified" says who held it once.
func GoogleClaims(claims OIDCClaims, policy GooglePolicy, groups GroupPolicy) OIDCClaims {
	claims.Sub = googleSubPrefix + claims.Sub
	claims.Groups = nil
	hosted := strings.ToLower(claims.HostedDomain)
	email := ""
	if claims.Email != nil && claims.EmailVerified {
		if e := strings.ToLower(*claims.Email); hosted != "" || isGmail(e) {
			email = e
		}
	}
	switch {
	case email != "" && slices.Contains(policy.Admins, email):
		claims.Groups = []string{groups.AdminGroup}
	case email != "" && slices.Contains(policy.Emails, email),
		hosted != "" && slices.Contains(policy.Domains, hosted):
		claims.Groups = []string{groups.LoginGroup}
	}
	return claims
}

func isGmail(email string) bool {
	return strings.HasSuffix(email, "@gmail.com") || strings.HasSuffix(email, "@googlemail.com")
}
