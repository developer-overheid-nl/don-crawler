package common

import "testing"

func TestAlternativePubliccodeURL(t *testing.T) {
	tests := []struct {
		name, in, want string
		ok             bool
	}{
		{"gitlab", "https://gitlab.com/group/repo/raw/main/publiccode.yml", "https://gitlab.com/group/repo/raw/main/publiccode.yaml", true},
		{"forgejo", "https://code.overheid.nl/Org/Repo/raw/branch/main/publiccode.yml", "https://code.overheid.nl/Org/Repo/raw/branch/main/publiccode.yaml", true},
		{"query kept", "https://example.org/raw/publiccode.yml?ref=main", "https://example.org/raw/publiccode.yaml?ref=main", true},
		{"gitlab files api", "https://gitlab.com/api/v4/projects/42/repository/files/publiccode.yml/raw?ref=main", "https://gitlab.com/api/v4/projects/42/repository/files/publiccode.yaml/raw?ref=main", true},
		{"files api already yaml", "https://gitlab.com/api/v4/projects/42/repository/files/publiccode.yaml/raw?ref=main", "", false},
		{"already yaml", "https://example.org/raw/publiccode.yaml", "", false},
		{"other file", "https://example.org/raw/mypubliccode.yml", "", false},
		{"empty", "", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := AlternativePubliccodeURL(tt.in)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("AlternativePubliccodeURL(%q) = %q, %t; want %q, %t", tt.in, got, ok, tt.want, tt.ok)
			}
		})
	}
}
