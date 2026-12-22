// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package runner

import "testing"

func TestCheckURLsRejects(t *testing.T) {
	bad := map[string][]string{
		"empty list":     nil,
		"empty entry":    {"http://127.0.0.1", " "},
		"ftp":            {"ftp://runner"},
		"userinfo":       {"http://u:p@runner"},
		"query":          {"http://runner/?q"},
		"empty query":    {"http://runner/?"},
		"fragment":       {"http://runner/#f"},
		"no host":        {"http://"},
		"not a URL":      {"http://[::1"},
		"relative":       {"runner:8080"},
		"bad port":       {"http://runner:http"},
		"opaque":         {"http:runner"},
		"bare host name": {"runner"},
		"public http ip": {"http://8.8.8.8"},
	}
	for name, urls := range bad {
		t.Run(name, func(t *testing.T) {
			if err := CheckURLs(urls); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestCheckURLsAccepts(t *testing.T) {
	for _, urls := range [][]string{
		{"http://127.0.0.1:8080"},
		{"https://runner.example.com/base/", "http://10.0.0.1:8080"},
		{"http://[::1]:9"},
	} {
		if err := CheckURLs(urls); err != nil {
			t.Errorf("%v: %v", urls, err)
		}
	}
}

// CheckURLs makes no lookups: a name nobody resolves passes.
func TestCheckURLsDoesNotLookUp(t *testing.T) {
	if err := CheckURLs([]string{"https://no-such-host.invalid"}); err != nil {
		t.Fatal(err)
	}
}
