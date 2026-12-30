package service

import "testing"

func TestHostMatchesTokenScope(t *testing.T) {
	cases := []struct {
		name string
		url  string
		host string
		want bool
	}{
		{name: "exact github default", url: "https://github.com/org/repo.git", host: "github.com", want: true},
		{name: "case insensitive", url: "https://GitHub.com/org/repo.git", host: "github.COM", want: true},
		{name: "porthost still matches hostname", url: "https://github.com:8443/org/repo.git", host: "github.com", want: true},
		{name: "userinfo ignored", url: "https://user@github.com/org/repo.git", host: "github.com", want: true},
		{name: "different host", url: "https://gitlab.com/org/repo.git", host: "github.com", want: false},
		{name: "manifest-only host", url: "https://evil.invalid/org/repo.git", host: "github.com", want: false},
		{name: "empty chosen host fails closed", url: "https://github.com/org/repo.git", host: "", want: false},
		{name: "whitespace chosen host fails closed", url: "https://github.com/org/repo.git", host: "  ", want: false},
		{name: "ssh remote has no https hostname", url: "git@github.com:org/repo.git", host: "github.com", want: false},
		{name: "relative path has no host", url: "/srv/repo.git", host: "github.com", want: false},
		{name: "malformed url", url: "https://%zz", host: "github.com", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hostMatchesTokenScope(tc.url, tc.host); got != tc.want {
				t.Fatalf("hostMatchesTokenScope(%q, %q) = %v, want %v", tc.url, tc.host, got, tc.want)
			}
		})
	}
}
