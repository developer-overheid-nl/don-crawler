package scanner

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/developer-overheid-nl/don-crawler/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Contracttests: een httptest.Server speelt de API van de forge na met
// opgenomen responses (testdata/<forge>) en legt elke request vast. Zo staan
// paden, query-parameters, headers, paginering, rate-limit-afhandeling en de
// vertaling naar een common.Repository vast, los van de client-library.

type recordedRequest struct {
	Method     string
	RequestURI string
	Header     http.Header
	At         time.Time
}

type requestLog struct {
	mu       sync.Mutex
	requests []recordedRequest
}

func (l *requestLog) add(r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.requests = append(l.requests, recordedRequest{
		Method:     r.Method,
		RequestURI: r.RequestURI,
		Header:     r.Header.Clone(),
		At:         time.Now(),
	})
}

func (l *requestLog) all() []recordedRequest {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]recordedRequest(nil), l.requests...)
}

// uris geeft "METHOD RequestURI" van alle requests in volgorde.
func (l *requestLog) uris() []string {
	var uris []string
	for _, r := range l.all() {
		uris = append(uris, r.Method+" "+r.RequestURI)
	}

	return uris
}

func (l *requestLog) count(requestURI string) int {
	n := 0

	for _, r := range l.all() {
		if r.RequestURI == requestURI {
			n++
		}
	}

	return n
}

// newContractServer start een server die elke request vastlegt en daarna aan
// handler doorgeeft.
func newContractServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *requestLog) {
	t.Helper()

	log := &requestLog{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		handler(w, r)
	}))
	t.Cleanup(server.Close)

	return server, log
}

func testdataFile(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)

	return data
}

// patchJSON past een opgenomen JSON-object aan.
func patchJSON(t *testing.T, data []byte, patch func(map[string]any)) []byte {
	t.Helper()

	var object map[string]any
	require.NoError(t, json.Unmarshal(data, &object))
	patch(object)

	out, err := json.Marshal(object)
	require.NoError(t, err)

	return out
}

// jsonArrayItems geeft de elementen van een opgenomen JSON-array.
func jsonArrayItems(t *testing.T, data []byte) []json.RawMessage {
	t.Helper()

	var items []json.RawMessage
	require.NoError(t, json.Unmarshal(data, &items))

	return items
}

func jsonArray(t *testing.T, items ...json.RawMessage) []byte {
	t.Helper()

	if items == nil {
		items = []json.RawMessage{}
	}

	out, err := json.Marshal(items)
	require.NoError(t, err)

	return out
}

func writeJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func mustTime(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.Parse(time.RFC3339Nano, value)
	require.NoError(t, err)

	return parsed
}

func drainRepositories(repositories chan common.Repository) []common.Repository {
	close(repositories)

	var out []common.Repository
	for repo := range repositories {
		out = append(out, repo)
	}

	return out
}

// assertRepository vergelijkt een common.Repository; tijden worden met Equal
// vergeleken zodat de tijdzone-representatie niet uitmaakt.
func assertRepository(t *testing.T, want, got common.Repository) {
	t.Helper()

	assert.True(t, want.CreatedAt.Equal(got.CreatedAt), "CreatedAt: want %s, got %s", want.CreatedAt, got.CreatedAt)
	assert.True(t, want.UpdatedAt.Equal(got.UpdatedAt), "UpdatedAt: want %s, got %s", want.UpdatedAt, got.UpdatedAt)

	want.CreatedAt, got.CreatedAt = time.Time{}, time.Time{}
	want.UpdatedAt, got.UpdatedAt = time.Time{}, time.Time{}

	assert.Equal(t, want, got)
}

func mustURL(t *testing.T, raw string) url.URL {
	t.Helper()

	u, err := url.Parse(raw)
	require.NoError(t, err)

	return *u
}

func assertHeaderAbsent(t *testing.T, header http.Header, names ...string) {
	t.Helper()

	for _, name := range names {
		assert.Empty(t, header.Values(name), "header %s", name)
	}
}

func nonEmptyUserAgent(t *testing.T, header http.Header) {
	t.Helper()

	assert.NotEmpty(t, strings.TrimSpace(header.Get("User-Agent")))
}
