package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/akhilrex/podgrab/db"
)

func TestDownloadRejectsFailedAndEmptyResponses(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		contentType string
		body        string
	}{
		{name: "403", status: http.StatusForbidden, contentType: "text/plain", body: "forbidden"},
		{name: "404", status: http.StatusNotFound, contentType: "text/html", body: "<html>missing</html>"},
		{name: "500", status: http.StatusInternalServerError, contentType: "text/html", body: "error"},
		{name: "empty", status: http.StatusOK, contentType: "audio/mpeg", body: ""},
		{name: "html", status: http.StatusOK, contentType: "text/html; charset=utf-8", body: "<html>not audio</html>"},
		{name: "plain", status: http.StatusOK, contentType: "text/plain", body: "not audio"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			t.Setenv("DATA", dataDir)
			srv := episodeServer(t, tc.status, tc.contentType, tc.body)

			got, err := Download(srv.URL+"/episode.mp3", "Episode One", "Show", "")
			if err == nil || got != "" {
				t.Fatalf("Download() = %q, %v; want an error and no path", got, err)
			}
			assertNoFiles(t, filepath.Join(dataDir, "Show"))
		})
	}
}

func TestDownloadKeepsAudioAndRetriesEmptyFile(t *testing.T) {
	const body = "ID3-audio"

	t.Run("audio mpeg", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("DATA", dataDir)
		srv := episodeServer(t, http.StatusOK, "audio/mpeg", body)

		got, err := Download(srv.URL+"/episode.mp3", "Episode One", "Show", "")
		if err != nil {
			t.Fatal(err)
		}
		assertFileContains(t, got, body)
		assertNoTempFiles(t, filepath.Join(dataDir, "Show"))
	})

	t.Run("octet stream", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("DATA", dataDir)
		srv := episodeServer(t, http.StatusOK, "application/octet-stream", body)

		got, err := Download(srv.URL+"/episode.mp3", "Episode One", "Show", "")
		if err != nil {
			t.Fatal(err)
		}
		assertFileContains(t, got, body)
	})

	t.Run("audio mp4", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("DATA", dataDir)
		srv := episodeServer(t, http.StatusOK, "audio/mp4", body)

		got, err := Download(srv.URL+"/episode.m4a", "Episode One", "Show", "")
		if err != nil {
			t.Fatal(err)
		}
		assertFileContains(t, got, body)
	})

	t.Run("missing content type", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("DATA", dataDir)
		srv := episodeServer(t, http.StatusOK, "", body)

		got, err := Download(srv.URL+"/episode.mp3", "Episode One", "Show", "")
		if err != nil {
			t.Fatal(err)
		}
		assertFileContains(t, got, body)
	})

	t.Run("zero byte file is fetched again", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("DATA", dataDir)
		srv := episodeServer(t, http.StatusOK, "audio/mpeg", body)
		folder := createDataFolderIfNotExists("Show")
		finalPath := filepath.Join(folder, getFileName(srv.URL+"/episode.mp3", "Episode One", ".mp3"))
		if err := os.WriteFile(finalPath, nil, 0644); err != nil {
			t.Fatal(err)
		}

		got, err := Download(srv.URL+"/episode.mp3", "Episode One", "Show", "")
		if err != nil {
			t.Fatal(err)
		}
		if got != finalPath {
			t.Fatalf("path = %q, want %q", got, finalPath)
		}
		assertFileContains(t, got, body)
	})

	t.Run("existing file is kept", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("DATA", dataDir)
		hits := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)

		folder := createDataFolderIfNotExists("Show")
		finalPath := filepath.Join(folder, getFileName(srv.URL+"/episode.mp3", "Episode One", ".mp3"))
		if err := os.WriteFile(finalPath, []byte("already"), 0644); err != nil {
			t.Fatal(err)
		}

		got, err := Download(srv.URL+"/episode.mp3", "Episode One", "Show", "")
		if err != nil {
			t.Fatal(err)
		}
		if hits != 0 {
			t.Fatalf("server hits = %d, want 0", hits)
		}
		assertFileContains(t, got, "already")
	})
}

func TestDownloadChecksTheFinalRedirect(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("DATA", dataDir)

	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/gone.mp3", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/missing.mp3", http.StatusFound)
	})
	mux.HandleFunc("/missing.mp3", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "missing", http.StatusNotFound)
	})
	mux.HandleFunc("/via.mp3", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/final.mp3", http.StatusFound)
	})
	mux.HandleFunc("/final.mp3", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte("redirected-audio"))
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	if _, err := Download(srv.URL+"/gone.mp3", "Missing Episode", "Show", ""); err == nil {
		t.Fatal("expected redirect to 404 to fail")
	}
	assertNoFiles(t, filepath.Join(dataDir, "Show"))

	got, err := Download(srv.URL+"/via.mp3", "Kept Episode", "Show", "")
	if err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, got, "redirected-audio")
}

func TestImageDownloadsRejectStatusAndEmptyBody(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{name: "404", status: http.StatusNotFound, body: "<html>missing</html>"},
		{name: "empty", status: http.StatusOK, body: ""},
	}
	for _, tc := range cases {
		t.Run("cover "+tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			t.Setenv("DATA", dataDir)
			srv := episodeServer(t, tc.status, "text/html", tc.body)
			got, err := DownloadPodcastCoverImage(srv.URL+"/cover.jpg", "Show")
			if err == nil || got != "" {
				t.Fatalf("DownloadPodcastCoverImage() = %q, %v", got, err)
			}
			assertNoFiles(t, filepath.Join(dataDir, "Show"))
		})
		t.Run("episode "+tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			t.Setenv("DATA", dataDir)
			srv := episodeServer(t, tc.status, "text/html", tc.body)
			got, err := DownloadImage(srv.URL+"/episode.jpg", "episode-1", "Show")
			if err == nil || got != "" {
				t.Fatalf("DownloadImage() = %q, %v", got, err)
			}
			assertNoFiles(t, filepath.Join(dataDir, "Show", "images"))
		})
	}

	t.Run("cover success", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("DATA", dataDir)
		srv := episodeServer(t, http.StatusOK, "image/jpeg", "jpeg-bytes")
		got, err := DownloadPodcastCoverImage(srv.URL+"/cover.jpg", "Show")
		if err != nil {
			t.Fatal(err)
		}
		assertFileContains(t, got, "jpeg-bytes")
	})
}

func TestDownloadUsesInjectedClient(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("DATA", dataDir)
	srv := episodeServer(t, http.StatusOK, "audio/mpeg", "injected")

	original := httpClientFactory
	t.Cleanup(func() { httpClientFactory = original })
	httpClientFactory = func() *http.Client {
		return &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				clone := r.Clone(r.Context())
				clone.URL.Scheme = "http"
				clone.URL.Host = srv.Listener.Addr().String()
				clone.RequestURI = ""
				return http.DefaultTransport.RoundTrip(clone)
			}),
		}
	}

	got, err := Download("http://downloads.example/episode.mp3", "Episode One", "Show", "")
	if err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, got, "injected")
}

func TestRecordDownloadedEpisodeRefusesFailures(t *testing.T) {
	originalDownload := downloadEpisodeFile
	originalMark := markEpisodeDownloaded
	t.Cleanup(func() {
		downloadEpisodeFile = originalDownload
		markEpisodeDownloaded = originalMark
	})

	var marked []string
	markEpisodeDownloaded = func(id string, location string) error {
		marked = append(marked, id+"|"+location)
		return nil
	}
	item := &db.PodcastItem{
		Base:    db.Base{ID: "item-1"},
		Title:   "Episode One",
		FileURL: "http://example.com/episode.mp3",
		Podcast: db.Podcast{Title: "Show"},
	}
	setting := &db.Setting{}

	downloadEpisodeFile = func(link, title, podcastName, prefix string) (string, error) {
		return "", errors.New("download failed: HTTP 404")
	}
	if err := recordDownloadedEpisode(item, setting); err == nil {
		t.Fatal("expected an error when the download fails")
	}
	if len(marked) != 0 {
		t.Fatalf("marked after failure: %v", marked)
	}

	downloadEpisodeFile = func(link, title, podcastName, prefix string) (string, error) {
		return "", nil
	}
	if err := recordDownloadedEpisode(item, setting); err == nil {
		t.Fatal("expected an error when the download path is empty")
	}
	if len(marked) != 0 {
		t.Fatalf("marked after empty path: %v", marked)
	}

	downloadEpisodeFile = func(link, title, podcastName, prefix string) (string, error) {
		return "/data/Show/episode-one.mp3", nil
	}
	if err := recordDownloadedEpisode(item, setting); err != nil {
		t.Fatal(err)
	}
	if len(marked) != 1 || marked[0] != "item-1|/data/Show/episode-one.mp3" {
		t.Fatalf("marked = %v", marked)
	}
}

func TestNextStatusForMissingFile(t *testing.T) {
	dir := t.TempDir()
	emptyPath := filepath.Join(dir, "empty.mp3")
	if err := os.WriteFile(emptyPath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	fullPath := filepath.Join(dir, "full.mp3")
	if err := os.WriteFile(fullPath, []byte("audio"), 0644); err != nil {
		t.Fatal(err)
	}
	missingPath := filepath.Join(dir, "gone.mp3")

	status, update := nextStatusForMissingFile("", true)
	if !update || status != db.NotDownloaded {
		t.Fatalf("empty path: update=%v status=%v", update, status)
	}

	status, update = nextStatusForMissingFile(emptyPath, true)
	if !update || status != db.NotDownloaded {
		t.Fatalf("zero-byte file: update=%v status=%v", update, status)
	}

	status, update = nextStatusForMissingFile(missingPath, true)
	if !update || status != db.Deleted {
		t.Fatalf("removed file with keep-deleted: update=%v status=%v", update, status)
	}

	status, update = nextStatusForMissingFile(missingPath, false)
	if !update || status != db.NotDownloaded {
		t.Fatalf("removed file: update=%v status=%v", update, status)
	}

	_, update = nextStatusForMissingFile(fullPath, true)
	if update {
		t.Fatal("a finished file should be left alone")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func episodeServer(t *testing.T, status int, contentType string, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.WriteHeader(status)
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func assertFileContains(t *testing.T, path string, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("file contents = %q, want %q", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0444 != 0444 {
		t.Fatalf("file mode = %v, want it to stay world-readable", info.Mode().Perm())
	}
}

func assertNoFiles(t *testing.T, dir string) {
	t.Helper()
	assertNoTempFiles(t, dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			t.Fatalf("unexpected file %s", entry.Name())
		}
	}
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".podgrab-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) > 0 {
		t.Fatalf("temporary files left behind: %v", matches)
	}
}
