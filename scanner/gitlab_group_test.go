package scanner

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/developer-overheid-nl/don-crawler/common"
)

func gitlabTestProject(id int, path string) map[string]any {
	return map[string]any{
		"id":                  id,
		"name":                path[strings.LastIndex(path, "/")+1:],
		"path_with_namespace": path,
		"default_branch":      "main",
		"web_url":             "https://gitlab.com/" + path,
		"http_url_to_repo":    "https://gitlab.com/" + path + ".git",
	}
}

// newGitlabGroupServer serves group "top" (id 1) with subgroup "top/sub" (id 2)
// and subsubgroup "top/sub/deep" (id 3). With include_subgroups, the projects
// of a group include those of all its subgroups, like the real GitLab API.
func newGitlabGroupServer(t *testing.T, perPage *[]string, calls *[]string) *httptest.Server {
	t.Helper()

	projects := map[int][]map[string]any{
		1: {gitlabTestProject(10, "top/a")},
		2: {gitlabTestProject(20, "top/sub/b")},
		3: {gitlabTestProject(30, "top/sub/deep/c")},
	}
	subgroups := map[int][]int{1: {2, 3}, 2: {3}, 3: {}}
	groups := map[int]map[string]any{
		1: {"id": 1, "full_path": "top"},
		2: {"id": 2, "full_path": "top/sub"},
		3: {"id": 3, "full_path": "top/sub/deep"},
	}

	var mu sync.Mutex

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*calls = append(*calls, r.URL.Path)
		*perPage = append(*perPage, r.URL.Query().Get("per_page"))
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")

		var id int

		switch {
		case r.URL.Path == "/api/v4/groups/top":
			_ = json.NewEncoder(w).Encode(groups[1])
		case fmtSscan(r.URL.Path, "/api/v4/groups/%d/projects", &id):
			result := append([]map[string]any{}, projects[id]...)
			if r.URL.Query().Get("include_subgroups") == "true" {
				for _, sub := range subgroups[id] {
					result = append(result, projects[sub]...)
				}
			}

			_ = json.NewEncoder(w).Encode(result)
		case fmtSscan(r.URL.Path, "/api/v4/groups/%d/descendant_groups", &id):
			result := []map[string]any{}
			for _, sub := range subgroups[id] {
				result = append(result, groups[sub])
			}

			_ = json.NewEncoder(w).Encode(result)
		default:
			http.NotFound(w, r)
		}
	}))
}

func fmtSscan(path, format string, id *int) bool {
	var rest string

	n, _ := fmt.Sscanf(path+" end", format+" %s", id, &rest)

	return n == 2 && rest == "end"
}

func TestScanGroupOfReposSendsEachProjectOnce(t *testing.T) {
	var perPage, calls []string

	server := newGitlabGroupServer(t, &perPage, &calls)
	defer server.Close()

	groupURL, err := url.Parse(server.URL + "/top")
	if err != nil {
		t.Fatal(err)
	}

	repositories := make(chan common.Repository, 100)

	if err := (GitLabScanner{}).ScanGroupOfRepos(*groupURL, common.Publisher{Name: "test"}, repositories); err != nil {
		t.Fatalf("ScanGroupOfRepos() error = %v", err)
	}

	close(repositories)

	seen := map[string]int{}
	for repo := range repositories {
		seen[repo.Name]++
	}

	want := []string{"top/a", "top/sub/b", "top/sub/deep/c"}
	if len(seen) != len(want) {
		t.Fatalf("projects = %v, want %v", seen, want)
	}

	for _, name := range want {
		if seen[name] != 1 {
			t.Fatalf("project %s sent %d times, want once (all: %v)", name, seen[name], seen)
		}
	}

	for _, call := range calls {
		if strings.HasSuffix(call, "/descendant_groups") {
			t.Fatalf("calls = %v, want no descendant_groups: include_subgroups already returns their projects", calls)
		}
	}

	if len(calls) != 2 {
		t.Fatalf("calls = %v, want GetGroup and one page of projects", calls)
	}

	if perPage[len(perPage)-1] != "100" {
		t.Fatalf("per_page = %q, want 100", perPage[len(perPage)-1])
	}
}
