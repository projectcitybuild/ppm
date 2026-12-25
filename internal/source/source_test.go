package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// testClient records waits instead of sleeping.
func testClient(waits *[]time.Duration) *client {
	c := newClient(1000)
	c.sleep = func(_ context.Context, d time.Duration) error {
		*waits = append(*waits, d.Round(time.Second))
		return nil
	}
	return c
}

func serve(t *testing.T, h http.HandlerFunc) string {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s.URL
}

func TestRetriesAfterRateLimit(t *testing.T) {
	calls := 0
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls == 1 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte("ok"))
	})
	var waits []time.Duration
	var body strings.Builder
	if err := testClient(&waits).Download(t.Context(), url, &body); err != nil {
		t.Fatal(err)
	}
	if body.String() != "ok" || len(waits) != 1 || waits[0] != 7*time.Second {
		t.Fatalf("body %q, waits %v", body.String(), waits)
	}
}

func TestWaitsWhenQuotaIsUsedUp(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Ratelimit-Remaining", "0")
		w.Header().Set("X-Ratelimit-Reset", "12")
	})
	var waits []time.Duration
	c := testClient(&waits)
	for range 2 {
		if err := c.Download(t.Context(), url, &strings.Builder{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(waits) != 1 || waits[0] != 12*time.Second {
		t.Fatalf("waits %v", waits)
	}
}

func TestGivesUpRatherThanRetryEarly(t *testing.T) {
	calls := 0
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	var waits []time.Duration
	err := testClient(&waits).Download(t.Context(), url, &strings.Builder{})
	if err == nil || calls != 1 || len(waits) != 0 {
		t.Fatalf("err %v, calls %d, waits %v", err, calls, waits)
	}
}

func TestServerErrorsBackOffThenFail(t *testing.T) {
	calls := 0
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadGateway)
	})
	var waits []time.Duration
	err := testClient(&waits).Download(t.Context(), url, &strings.Builder{})
	if err == nil || calls != maxAttempts || len(waits) != 3 || waits[2] != 8*time.Second {
		t.Fatalf("err %v, calls %d, waits %v", err, calls, waits)
	}
}

func TestModrinthResolve(t *testing.T) {
	const versions = `[
		{"id":"a","version_number":"1.0","version_type":"release","date_published":"2025-01-01T00:00:00Z",
		 "files":[{"url":"u1","filename":"p.jar","primary":true,"hashes":{"sha512":"h1"}}]},
		{"id":"c","version_number":"2.0-beta","version_type":"beta","date_published":"2025-03-01T00:00:00Z",
		 "files":[{"url":"u3","filename":"p.jar","primary":true}]},
		{"id":"b","version_number":"1.1","version_type":"release","date_published":"2025-02-01T00:00:00Z",
		 "files":[{"url":"docs","filename":"p.zip"},{"url":"other","filename":"x.jar"},{"url":"u2","filename":"p.jar","primary":true}]}]`
	var filtered bool
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		filtered = r.URL.Query().Has("game_versions")
		w.Write([]byte(versions))
	})
	m := &Modrinth{newClient(1000), url}
	for _, test := range []struct {
		query    Query
		want     string
		filtered bool
	}{
		{Query{}, "u2", true},
		{Query{Prerelease: true}, "u3", true},
		{Query{Version: "1.0"}, "u1", false},
		{Query{Version: "c"}, "u3", false},
		{Query{Version: "9"}, "", false},
	} {
		r, err := m.Resolve(t.Context(), test.query)
		if r.URL != test.want || (err == nil) != (test.want != "") || filtered != test.filtered {
			t.Errorf("%+v: got %q, err %v, filtered %v", test.query, r.URL, err, filtered)
		}
	}
}

func TestHangarExternalDownload(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"result":[{"id":1,"name":"1.0","downloads":{"PAPER":{"fileInfo":null,"externalUrl":"https://example.com/x","downloadUrl":null}}}]}`))
	})
	_, err := (&Hangar{newClient(1000), url}).Resolve(t.Context(), Query{ID: "x"})
	if err == nil || !strings.Contains(err.Error(), "https://example.com/x") {
		t.Fatal(err)
	}
}

func TestSpigotRejectsWhatItCannotDownload(t *testing.T) {
	for _, body := range []string{
		`{"premium":true,"file":{"type":".jar"}}`,
		`{"external":true,"file":{"type":"external"}}`,
		`{"file":{"type":".zip"}}`,
	} {
		url := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) })
		if _, err := (&Spigot{newClient(1000), url}).Resolve(t.Context(), Query{ID: "1"}); err == nil {
			t.Errorf("no error for %s", body)
		}
	}
}

func TestTestedOn(t *testing.T) {
	if !testedOn([]string{"1.21"}, "1.21.4") || testedOn([]string{"1.2"}, "1.21.4") {
		t.Fatal("wrong match")
	}
}

func TestGitHubRateLimit(t *testing.T) {
	calls := 0
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls == 1 {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(30*time.Second).Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
		}
	})
	var waits []time.Duration
	if err := testClient(&waits).Download(t.Context(), url, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if len(waits) != 1 || waits[0] < 28*time.Second || waits[0] > 30*time.Second {
		t.Fatalf("waits %v", waits)
	}
}

func TestPlainForbiddenIsNotRetried(t *testing.T) {
	calls := 0
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusForbidden)
	})
	var waits []time.Duration
	if err := testClient(&waits).Download(t.Context(), url, &strings.Builder{}); err == nil || calls != 1 {
		t.Fatalf("err %v, calls %d", err, calls)
	}
}

// The last API request of the hour must not stop the download that follows,
// and the token must not be sent with it.
func TestGitHubDownloadIsSeparateFromAPI(t *testing.T) {
	var auth []string
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		if r.URL.Path == "/repos/o/r/releases/latest" {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
			w.Write([]byte(`{"tag_name":"v1","assets":[{"id":7,"name":"P.jar","browser_download_url":"http://` + r.Host + `/P.jar","digest":"sha256:abc"}]}`))
		}
	})
	t.Setenv("GITHUB_TOKEN", "secret")
	g := NewGitHub()
	g.base = url
	r, err := g.Resolve(t.Context(), Query{ID: "o/r"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != "v1" || r.VersionID != "7" || r.HashAlgo != "sha256" || r.Hash != "abc" {
		t.Fatalf("%+v", r)
	}
	if err := g.Download(t.Context(), r.URL, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	if len(auth) != 2 || auth[0] != "Bearer secret" || auth[1] != "" {
		t.Fatalf("authorization headers %q", auth)
	}
}

func TestPickAsset(t *testing.T) {
	for _, test := range []struct{ files, pattern, want string }{
		{"P.jar P-sources.jar P-javadoc.jar notes.txt", "", "P.jar"},
		{"X-1.jar XChat-1.jar", "", ""},
		{"X-1.jar XChat-1.jar", "X-*.jar", "X-1.jar"},
		{"X-1.jar XChat-1.jar", "X*.jar", ""},
		{"X-1.jar", "Y*.jar", ""},
		{"X-1.jar", "[", ""},
		{"X.zip", "", ""},
	} {
		var assets []githubAsset
		for _, name := range strings.Fields(test.files) {
			assets = append(assets, githubAsset{Name: name})
		}
		got, err := pickAsset(assets, test.pattern)
		if got.Name != test.want || (err == nil) != (test.want != "") {
			t.Errorf("%+v: got %q, err %v", test, got.Name, err)
		}
	}
}
