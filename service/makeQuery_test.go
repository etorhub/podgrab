package service

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/akhilrex/podgrab/db"
)

// useTempSettings points CONFIG and DATA at a temporary library and opens sqlite.
func useTempSettings(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	configDir := path.Join(root, "config")
	dataDir := path.Join(root, "data")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG", configDir)
	t.Setenv("DATA", dataDir)

	database, err := db.Init()
	if err != nil {
		t.Fatal(err)
	}
	db.Migrate()
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sqlDB.Close()
	})
}

func TestMakeQuerySendsDefaultUserAgent(t *testing.T) {
	useTempSettings(t)
	if !strings.Contains(defaultUserAgent, "https://github.com/etorhub/podgrab") {
		t.Fatalf("default agent = %q", defaultUserAgent)
	}

	const payload = "feed-body"
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()

	body, err := makeQuery(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got != defaultUserAgent {
		t.Fatalf("User-Agent = %q", got)
	}
	if string(body) != payload {
		t.Fatalf("body = %q", body)
	}
}

func TestMakeQuerySendsConfiguredUserAgent(t *testing.T) {
	useTempSettings(t)
	const want = "CustomPodcastClient/2.0"
	setting := db.GetOrCreateSetting()
	setting.UserAgent = want
	if err := db.UpdateSettings(setting); err != nil {
		t.Fatal(err)
	}

	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	if _, err := makeQuery(server.URL); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("User-Agent = %q", got)
	}
}

func TestMakeQueryRejectsNonSuccessStatus(t *testing.T) {
	useTempSettings(t)
	const htmlBody = "<html>denied</html>"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(htmlBody))
	}))
	defer server.Close()

	body, err := makeQuery(server.URL)
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v", err)
	}
	if body != nil {
		t.Fatalf("body = %q", body)
	}
	if strings.Contains(err.Error(), htmlBody) {
		t.Fatalf("error includes response body: %v", err)
	}

	if _, err := AddPodcast(server.URL); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("AddPodcast err = %v", err)
	}
	var podcasts []db.Podcast
	if err := db.GetAllPodcasts(&podcasts, ""); err != nil {
		t.Fatal(err)
	}
	if len(podcasts) != 0 {
		t.Fatalf("podcasts saved = %d", len(podcasts))
	}
}
