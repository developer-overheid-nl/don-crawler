package crawler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/developer-overheid-nl/don-crawler/common"
)

func TestEnsurePubliccodeFileFindsPubliccodeYamlFallback(t *testing.T) {
	tests := []struct {
		name    string
		present []string
		want    string
	}{
		{"yml only", []string{"/raw/main/publiccode.yml"}, "/raw/main/publiccode.yml"},
		{"yaml only", []string{"/raw/main/publiccode.yaml"}, "/raw/main/publiccode.yaml"},
		{"both prefers yml", []string{"/raw/main/publiccode.yml", "/raw/main/publiccode.yaml"}, "/raw/main/publiccode.yml"},
		{"neither", nil, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for _, p := range tt.present {
					if r.URL.Path == p {
						return
					}
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			defer server.Close()

			repository := common.Repository{Name: "org/repo", FileRawURL: server.URL + "/raw/main/publiccode.yml"}
			(&Crawler{}).ensurePubliccodeFile(context.Background(), &repository)

			want := ""
			if tt.want != "" {
				want = server.URL + tt.want
			}
			if repository.FileRawURL != want {
				t.Fatalf("FileRawURL = %q, want %q", repository.FileRawURL, want)
			}
		})
	}
}
