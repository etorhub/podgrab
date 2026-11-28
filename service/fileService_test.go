package service

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/akhilrex/podgrab/db"
)

func setupServiceTest(t *testing.T) {
	t.Helper()
	t.Setenv("CONFIG", t.TempDir())
	t.Setenv("DATA", t.TempDir())
	database, err := db.Init()
	if err != nil {
		t.Fatalf("db init: %v", err)
	}
	db.Migrate()
	t.Cleanup(func() {
		sqlDB, err := database.DB()
		if err == nil {
			sqlDB.Close()
		}
	})
	setting := db.GetOrCreateSetting()
	setting.MaxDownloadConcurrency = 1
	if err := db.UpdateSettings(setting); err != nil {
		t.Fatalf("settings: %v", err)
	}
}

func episodeFilePath(link, title, podcast, prefix string) string {
	fileName := getFileName(link, title, "", ".mp3")
	if prefix != "" {
		fileName = prefix + "-" + fileName
	}
	return path.Join(createDataFolderIfNotExists(podcast, ""), fileName)
}

func coverFilePath(link, podcast string) string {
	return path.Join(createDataFolderIfNotExists(podcast, ""), getFileName(link, "folder", "", ".jpg"))
}

func episodeImagePath(link, episodeID, podcast string) string {
	folder := createDataFolderIfNotExists(podcast, "")
	return path.Join(createFolder("images", folder), getFileName(link, episodeID, episodeID, ".jpg"))
}

func assertNoTempDownloads(t *testing.T) {
	t.Helper()
	err := filepath.Walk(os.Getenv("DATA"), func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasPrefix(info.Name(), ".podgrab-download-") {
			t.Errorf("temp download left behind: %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertAbsent(t *testing.T, filePath string) {
	t.Helper()
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be absent, stat err = %v", filePath, err)
	}
}

func TestDownloadEpisodeResponses(t *testing.T) {
	setupServiceTest(t)
	cases := []struct {
		name        string
		status      int
		contentType string
		body        string
		wantOK      bool
	}{
		{name: "forbidden", status: http.StatusForbidden, contentType: "text/plain", body: "no"},
		{name: "not found", status: http.StatusNotFound, contentType: "text/html", body: "missing"},
		{name: "empty body", status: http.StatusOK, contentType: "audio/mpeg"},
		{name: "html", status: http.StatusOK, contentType: "text/html", body: "<html></html>"},
		{name: "html charset", status: http.StatusOK, contentType: "text/html; charset=utf-8", body: "<html></html>"},
		{name: "plain", status: http.StatusOK, contentType: "text/plain", body: "not audio"},
		{name: "plain charset", status: http.StatusOK, contentType: "text/plain; charset=utf-8", body: "not audio"},
		{name: "mpeg", status: http.StatusOK, contentType: "audio/mpeg", body: "mpeg-bytes", wantOK: true},
		{name: "mp4 audio", status: http.StatusOK, contentType: "audio/mp4", body: "mp4-bytes", wantOK: true},
		{name: "octet stream", status: http.StatusOK, contentType: "application/octet-stream", body: "bin", wantOK: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				w.WriteHeader(tc.status)
				if tc.body != "" {
					w.Write([]byte(tc.body))
				}
			}))
			t.Cleanup(srv.Close)

			link := srv.URL + "/episode.mp3"
			dest := episodeFilePath(link, tc.name, "Show "+tc.name, "")
			got, err := Download(link, tc.name, "Show "+tc.name, "", "", "")
			if tc.wantOK {
				if err != nil {
					t.Fatal(err)
				}
				if got != dest {
					t.Fatalf("path = %q, want %q", got, dest)
				}
				data, readErr := os.ReadFile(got)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if string(data) != tc.body {
					t.Fatalf("body = %q", data)
				}
			} else if err == nil || got != "" {
				t.Fatalf("got path %q err %v, want failure", got, err)
			} else {
				assertAbsent(t, dest)
			}
			assertNoTempDownloads(t)
		})
	}
}

func TestDownloadAcceptsMissingContentType(t *testing.T) {
	setupServiceTest(t)
	const body = "raw-bytes"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	original := httpClient
	httpClient = func() *http.Client {
		base := original()
		return &http.Client{
			CheckRedirect: base.CheckRedirect,
			Transport: stripContentType{
				base: base.Transport,
			},
		}
	}
	t.Cleanup(func() { httpClient = original })

	link := srv.URL + "/episode.mp3"
	got, err := Download(link, "Episode", "Show", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != body {
		t.Fatalf("body = %q", data)
	}
	assertNoTempDownloads(t)
}

// stripContentType removes the header the Go server would sniff into text/plain.
type stripContentType struct {
	base http.RoundTripper
}

func (s stripContentType) RoundTrip(req *http.Request) (*http.Response, error) {
	base := s.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Header.Del("Content-Type")
	return resp, nil
}

func TestDownloadReplacesZeroByteFile(t *testing.T) {
	setupServiceTest(t)
	const body = "real-audio"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	link := srv.URL + "/episode.mp3"
	dest := episodeFilePath(link, "Episode", "Show", "")
	if err := os.WriteFile(dest, nil, 0644); err != nil {
		t.Fatal(err)
	}
	got, err := Download(link, "Episode", "Show", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != dest {
		t.Fatalf("path = %q", got)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != body {
		t.Fatalf("body = %q", data)
	}
	assertNoTempDownloads(t)
}

func TestDownloadKeepsExistingFile(t *testing.T) {
	setupServiceTest(t)
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		http.Error(w, "should not be fetched", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	link := srv.URL + "/episode.mp3"
	dest := episodeFilePath(link, "Episode", "Show", "")
	if err := os.WriteFile(dest, []byte("already-there"), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := Download(link, "Episode", "Show", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != dest {
		t.Fatalf("path = %q", got)
	}
	if hit {
		t.Fatal("existing file was fetched again")
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "already-there" {
		t.Fatalf("body = %q", data)
	}
}

func TestDownloadFollowsRedirectToFinalResponse(t *testing.T) {
	setupServiceTest(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/audio.mp3", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte("after-redirect"))
	})
	mux.HandleFunc("/go.mp3", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/audio.mp3", http.StatusFound)
	})
	mux.HandleFunc("/missing.mp3", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/gone.mp3", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/missing.mp3", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	got, err := Download(srv.URL+"/go.mp3", "Redirected", "Show", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "after-redirect" {
		t.Fatalf("body = %q", data)
	}

	gone := episodeFilePath(srv.URL+"/gone.mp3", "Missing", "Show", "")
	if _, err := Download(srv.URL+"/gone.mp3", "Missing", "Show", "", "", ""); err == nil {
		t.Fatal("expected redirect to 404 to fail")
	}
	assertAbsent(t, gone)
	assertNoTempDownloads(t)
}

func TestDownloadUsesInjectableClient(t *testing.T) {
	setupServiceTest(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/audio.mp3" {
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Write([]byte("audio"))
			return
		}
		http.Redirect(w, r, "/audio.mp3", http.StatusFound)
	}))
	t.Cleanup(srv.Close)

	original := httpClient
	httpClient = func() *http.Client {
		return &http.Client{
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	t.Cleanup(func() { httpClient = original })

	dest := episodeFilePath(srv.URL+"/start.mp3", "Episode", "Show", "")
	if _, err := Download(srv.URL+"/start.mp3", "Episode", "Show", "", "", ""); err == nil {
		t.Fatal("expected the injected client to stop on the redirect")
	}
	assertAbsent(t, dest)
	assertNoTempDownloads(t)
}

func TestImageDownloadRejectsFailedResponses(t *testing.T) {
	setupServiceTest(t)
	cases := []struct {
		name   string
		status int
		body   string
		wantOK bool
	}{
		{name: "cover not found", status: http.StatusNotFound, body: "missing"},
		{name: "cover empty", status: http.StatusOK},
		{name: "cover ok", status: http.StatusOK, body: "jpeg-bytes", wantOK: true},
		{name: "episode not found", status: http.StatusNotFound, body: "missing"},
		{name: "episode empty", status: http.StatusOK},
		{name: "episode ok", status: http.StatusOK, body: "jpeg-bytes", wantOK: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				if tc.body != "" {
					w.Write([]byte(tc.body))
				}
			}))
			t.Cleanup(srv.Close)

			var got string
			var err error
			var dest string
			if strings.HasPrefix(tc.name, "cover") {
				dest = coverFilePath(srv.URL+"/folder.jpg", tc.name)
				got, err = DownloadPodcastCoverImage(srv.URL+"/folder.jpg", tc.name, "")
			} else {
				dest = episodeImagePath(srv.URL+"/image.jpg", "episode-1", tc.name)
				got, err = DownloadImage(srv.URL+"/image.jpg", "episode-1", tc.name, "")
			}
			if tc.wantOK {
				if err != nil {
					t.Fatal(err)
				}
				data, readErr := os.ReadFile(got)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if string(data) != tc.body {
					t.Fatalf("body = %q", data)
				}
				if got != dest {
					t.Fatalf("path = %q, want %q", got, dest)
				}
			} else if err == nil || got != "" {
				t.Fatalf("got path %q err %v, want failure", got, err)
			} else {
				assertAbsent(t, dest)
			}
			assertNoTempDownloads(t)
		})
	}
}

func TestLongTitleDownloadsUnderTruncatedName(t *testing.T) {
	setupServiceTest(t)
	const body = "long-audio"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	title := strings.Repeat("a", 300)
	item := addEpisode(t, "Long Show", title, srv.URL+"/episode.mp3", db.NotDownloaded, "")
	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}
	item = mustItem(t, item.ID)
	if item.DownloadStatus != db.Downloaded {
		t.Fatalf("status=%d", item.DownloadStatus)
	}
	base := path.Base(item.DownloadPath)
	if len(base) > maxComponentBytes || !utf8.ValidString(base) {
		t.Fatalf("name %q len=%d", base, len(base))
	}
	want := plainEpisodeFileName(title, item.ID, "", ".mp3")
	if base != want {
		t.Fatalf("name = %q, want %q", base, want)
	}
	data, err := os.ReadFile(item.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, []byte(body)) {
		t.Fatalf("body = %q", data)
	}
}

func TestCollidingLongTitlesDownloadDifferentFiles(t *testing.T) {
	setupServiceTest(t)
	const body = "shared-stem"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	podcast := db.Podcast{Title: "Long Show", URL: "https://example.com/long"}
	if err := db.CreatePodcast(&podcast); err != nil {
		t.Fatal(err)
	}
	stem := strings.Repeat("a", 300)
	var items [2]db.PodcastItem
	for i, extra := range []string{"one", "two"} {
		items[i] = db.PodcastItem{
			PodcastID:      podcast.ID,
			Title:          stem + extra,
			FileURL:        srv.URL + "/episode.mp3",
			GUID:           extra,
			DownloadStatus: db.NotDownloaded,
		}
		if err := db.CreatePodcastItem(&items[i]); err != nil {
			t.Fatal(err)
		}
	}

	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	plain := plainEpisodeFileName(items[0].Title, items[0].ID, "", ".mp3")
	for _, item := range items {
		got := mustItem(t, item.ID)
		if got.DownloadStatus != db.Downloaded {
			t.Fatalf("status=%d title=%q", got.DownloadStatus, item.Title)
		}
		base := path.Base(got.DownloadPath)
		if len(base) > maxComponentBytes || !utf8.ValidString(base) {
			t.Fatalf("name %q len=%d", base, len(base))
		}
		if base == plain {
			t.Fatalf("collision kept the plain name %q", base)
		}
		if seen[base] {
			t.Fatalf("duplicate name %q", base)
		}
		seen[base] = true
		data, err := os.ReadFile(got.DownloadPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasSuffix(data, []byte(body)) {
			t.Fatalf("body = %q", data)
		}
		show := path.Base(path.Dir(got.DownloadPath))
		if strings.ContainsAny(show, `/\`) || strings.ContainsAny(base, `/\`) {
			t.Fatalf("path escaped: %s", got.DownloadPath)
		}
	}
}
