package service

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/akhilrex/podgrab/db"
)

func setDontDownloadDeleted(t *testing.T, enabled bool) {
	t.Helper()
	setting := db.GetOrCreateSetting()
	setting.DontDownloadDeletedFromDisk = enabled
	setting.MaxDownloadConcurrency = 1
	if err := db.UpdateSettings(setting); err != nil {
		t.Fatal(err)
	}
}

func addEpisode(t *testing.T, podcastTitle, itemTitle, fileURL string, status db.DownloadStatus, downloadPath string) db.PodcastItem {
	t.Helper()
	podcast := db.Podcast{Title: podcastTitle, URL: "https://example.com/" + podcastTitle}
	if err := db.CreatePodcast(&podcast); err != nil {
		t.Fatal(err)
	}
	item := db.PodcastItem{
		PodcastID:      podcast.ID,
		Title:          itemTitle,
		FileURL:        fileURL,
		DownloadStatus: status,
		DownloadPath:   downloadPath,
	}
	if err := db.CreatePodcastItem(&item); err != nil {
		t.Fatal(err)
	}
	return item
}

func mustItem(t *testing.T, id string) db.PodcastItem {
	t.Helper()
	var item db.PodcastItem
	if err := db.GetPodcastItemById(id, &item); err != nil {
		t.Fatal(err)
	}
	return item
}

func dataFiles(t *testing.T) []string {
	t.Helper()
	var names []string
	err := filepath.Walk(os.Getenv("DATA"), func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestDownloadMissingEpisodesDoesNotMarkFailures(t *testing.T) {
	setupServiceTest(t)
	const audio = "episode-audio"
	mux := http.NewServeMux()
	mux.HandleFunc("/missing.mp3", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/empty.mp3", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/ok.mp3", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(audio))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	missing := addEpisode(t, "Missing Show", "Missing", srv.URL+"/missing.mp3", db.NotDownloaded, "")
	empty := addEpisode(t, "Empty Show", "Empty", srv.URL+"/empty.mp3", db.NotDownloaded, "")
	ok := addEpisode(t, "Ok Show", "Ok", srv.URL+"/ok.mp3", db.NotDownloaded, "")

	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}

	missing = mustItem(t, missing.ID)
	if missing.DownloadStatus != db.NotDownloaded || missing.DownloadPath != "" {
		t.Fatalf("failed episode status=%d path=%q", missing.DownloadStatus, missing.DownloadPath)
	}
	empty = mustItem(t, empty.ID)
	if empty.DownloadStatus != db.NotDownloaded || empty.DownloadPath != "" {
		t.Fatalf("empty episode status=%d path=%q", empty.DownloadStatus, empty.DownloadPath)
	}
	ok = mustItem(t, ok.ID)
	if ok.DownloadStatus != db.Downloaded {
		t.Fatalf("audio episode status=%d", ok.DownloadStatus)
	}
	data, err := os.ReadFile(ok.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, []byte(audio)) {
		t.Fatalf("body = %q", data)
	}
	files := dataFiles(t)
	if len(files) != 1 {
		t.Fatalf("files = %v", files)
	}
}

func TestDownloadSingleEpisodeUsesSameSuccessRule(t *testing.T) {
	setupServiceTest(t)
	const audio = "single-audio"
	mux := http.NewServeMux()
	mux.HandleFunc("/missing.mp3", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusForbidden)
	})
	mux.HandleFunc("/ok.mp3", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(audio))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	failed := addEpisode(t, "Failed Show", "Failed", srv.URL+"/missing.mp3", db.NotDownloaded, "")
	if err := DownloadSingleEpisode(failed.ID); err == nil {
		t.Fatal("expected download error")
	}
	failed = mustItem(t, failed.ID)
	if failed.DownloadStatus != db.NotDownloaded || failed.DownloadPath != "" {
		t.Fatalf("failed episode status=%d path=%q", failed.DownloadStatus, failed.DownloadPath)
	}

	ok := addEpisode(t, "Ok Show", "Ok", srv.URL+"/ok.mp3", db.NotDownloaded, "")
	if err := DownloadSingleEpisode(ok.ID); err != nil {
		t.Fatal(err)
	}
	ok = mustItem(t, ok.ID)
	if ok.DownloadStatus != db.Downloaded {
		t.Fatalf("status=%d", ok.DownloadStatus)
	}
	data, err := os.ReadFile(ok.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, []byte(audio)) {
		t.Fatalf("body = %q", data)
	}
}

func TestCheckMissingFilesResetsFailedDownloads(t *testing.T) {
	setupServiceTest(t)
	setDontDownloadDeleted(t, true)

	emptyPath := addEpisode(t, "Empty Path", "Empty Path", "https://example.com/a.mp3", db.Downloaded, "")

	zeroPath := filepath.Join(os.Getenv("DATA"), "zero.mp3")
	if err := os.WriteFile(zeroPath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	zero := addEpisode(t, "Zero", "Zero", "https://example.com/b.mp3", db.Downloaded, zeroPath)

	gonePath := filepath.Join(os.Getenv("DATA"), "gone.mp3")
	gone := addEpisode(t, "Gone", "Gone", "https://example.com/c.mp3", db.Downloaded, gonePath)

	if err := CheckMissingFiles(); err != nil {
		t.Fatal(err)
	}

	emptyPath = mustItem(t, emptyPath.ID)
	if emptyPath.DownloadStatus != db.NotDownloaded {
		t.Fatalf("empty path status=%d", emptyPath.DownloadStatus)
	}
	zero = mustItem(t, zero.ID)
	if zero.DownloadStatus != db.NotDownloaded || zero.DownloadPath != "" {
		t.Fatalf("zero-byte status=%d path=%q", zero.DownloadStatus, zero.DownloadPath)
	}
	if _, err := os.Stat(zeroPath); !os.IsNotExist(err) {
		t.Fatalf("zero-byte file still present: %v", err)
	}
	gone = mustItem(t, gone.ID)
	if gone.DownloadStatus != db.Deleted {
		t.Fatalf("missing file status=%d", gone.DownloadStatus)
	}
}

func TestCheckMissingFilesRetriesMissingFileWhenSettingIsOff(t *testing.T) {
	setupServiceTest(t)
	setDontDownloadDeleted(t, false)

	gonePath := filepath.Join(os.Getenv("DATA"), "gone.mp3")
	gone := addEpisode(t, "Gone", "Gone", "https://example.com/c.mp3", db.Downloaded, gonePath)
	if err := CheckMissingFiles(); err != nil {
		t.Fatal(err)
	}
	gone = mustItem(t, gone.ID)
	if gone.DownloadStatus != db.NotDownloaded {
		t.Fatalf("status=%d", gone.DownloadStatus)
	}
}

func TestLaterRunRetriesZeroByteDownload(t *testing.T) {
	setupServiceTest(t)
	setDontDownloadDeleted(t, true)
	const audio = "fetched-again"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(audio))
	}))
	t.Cleanup(srv.Close)

	link := srv.URL + "/episode.mp3"
	dest := episodeFilePath(link, "Episode", "Show", "")
	if err := os.WriteFile(dest, nil, 0644); err != nil {
		t.Fatal(err)
	}
	item := addEpisode(t, "Show", "Episode", link, db.Downloaded, dest)

	if err := CheckMissingFiles(); err != nil {
		t.Fatal(err)
	}
	item = mustItem(t, item.ID)
	if item.DownloadStatus != db.NotDownloaded {
		t.Fatalf("status after check=%d", item.DownloadStatus)
	}

	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}
	item = mustItem(t, item.ID)
	if item.DownloadStatus != db.Downloaded {
		t.Fatalf("status after retry=%d", item.DownloadStatus)
	}
	data, err := os.ReadFile(item.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, []byte(audio)) {
		t.Fatalf("body = %q", data)
	}
}

func TestAddPodcastItemsKeepsStoredDownloadPath(t *testing.T) {
	setupServiceTest(t)
	const guid = "guid-kept"
	feed := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
  <channel>
    <title>Renamed Show</title>
    <item>
      <title>A different title with : colon / slash</title>
      <guid>` + guid + `</guid>
      <pubDate>Mon, 02 Jan 2006 15:04:05 -0700</pubDate>
      <enclosure url="https://example.com/new.mp3" type="audio/mpeg"/>
    </item>
  </channel>
</rss>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		w.Write([]byte(feed))
	}))
	t.Cleanup(srv.Close)

	podcast := db.Podcast{Title: "Show", URL: srv.URL}
	if err := db.CreatePodcast(&podcast); err != nil {
		t.Fatal(err)
	}
	stored := filepath.Join(os.Getenv("DATA"), "already-there.mp3")
	if err := os.WriteFile(stored, []byte("kept"), 0644); err != nil {
		t.Fatal(err)
	}
	item := db.PodcastItem{
		PodcastID:      podcast.ID,
		Title:          "Original",
		GUID:           guid,
		FileURL:        "https://example.com/old.mp3",
		DownloadPath:   stored,
		DownloadStatus: db.Downloaded,
	}
	if err := db.CreatePodcastItem(&item); err != nil {
		t.Fatal(err)
	}

	if err := AddPodcastItems(&podcast, false); err != nil {
		t.Fatal(err)
	}
	got := mustItem(t, item.ID)
	if got.DownloadPath != stored || got.DownloadStatus != db.Downloaded || got.Title != "Original" {
		t.Fatalf("path=%q status=%d title=%q", got.DownloadPath, got.DownloadStatus, got.Title)
	}
}

func TestDownloadReusesStoredPath(t *testing.T) {
	setupServiceTest(t)
	const body = "stored-audio"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	stored := filepath.Join(os.Getenv("DATA"), "kept-name.mp3")
	title := "Episode With: Colon"
	item := addEpisode(t, "Show", title, srv.URL+"/episode.mp3", db.NotDownloaded, stored)
	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}
	item = mustItem(t, item.ID)
	if item.DownloadStatus != db.Downloaded || item.DownloadPath != stored {
		t.Fatalf("status=%d path=%q", item.DownloadStatus, item.DownloadPath)
	}
	data, err := os.ReadFile(stored)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, []byte(body)) {
		t.Fatalf("body = %q", data)
	}
	computed := filepath.Join(podcastDirectory("Show", item.PodcastID), plainEpisodeFileName(title, item.ID, "", ".mp3"))
	if computed != stored {
		if _, statErr := os.Stat(computed); !os.IsNotExist(statErr) {
			t.Fatalf("new file created at %s", computed)
		}
	}

	if err := CheckMissingFiles(); err != nil {
		t.Fatal(err)
	}
	item = mustItem(t, item.ID)
	if item.DownloadPath != stored || item.DownloadStatus != db.Downloaded {
		t.Fatalf("after check status=%d path=%q", item.DownloadStatus, item.DownloadPath)
	}
}

func TestDownloadSingleEpisodeReusesStoredPath(t *testing.T) {
	setupServiceTest(t)
	const body = "single-stored"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	stored := filepath.Join(os.Getenv("DATA"), "single-kept.mp3")
	item := addEpisode(t, "Show", "Other: Title", srv.URL+"/episode.mp3", db.NotDownloaded, stored)
	if err := DownloadSingleEpisode(item.ID); err != nil {
		t.Fatal(err)
	}
	item = mustItem(t, item.ID)
	if item.DownloadStatus != db.Downloaded || item.DownloadPath != stored {
		t.Fatalf("status=%d path=%q", item.DownloadStatus, item.DownloadPath)
	}
	data, err := os.ReadFile(stored)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, []byte(body)) {
		t.Fatalf("body = %q", data)
	}
}
