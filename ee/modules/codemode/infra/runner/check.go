// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package runner

// CheckURLs applies to urls the rules New applies to Config.URLs, with no lookup: the list is not
// empty and every entry is an http or https address without user information, query or fragment
// (http only for a loopback, private, link-local or CGNAT address). The error names an entry by
// position only, as the entry may hold a password.
func CheckURLs(urls []string) error {
	_, err := parseTargets(urls)
	return err
}
