package controllers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/akhilrex/podgrab/db"
	"github.com/bogem/id3v2/v2"
	"github.com/gin-gonic/gin"
)

func setupControllerDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("CONFIG", t.TempDir())
	t.Setenv("DATA", t.TempDir())
	database, err := db.Init()
	if err != nil {
		t.Fatal(err)
	}
	db.Migrate()
	t.Cleanup(func() {
		sqlDB, err := database.DB()
		if err == nil {
			sqlDB.Close()
		}
	})
}

func TestRetagDownloadedEpisodesHandler(t *testing.T) {
	setupControllerDB(t)
	path := filepath.Join(t.TempDir(), "episode.mp3")
	if err := os.WriteFile(path, []byte("already-on-disk"), 0644); err != nil {
		t.Fatal(err)
	}
	podcast := db.Podcast{Title: "The Show", URL: "https://example.com/show"}
	if err := db.CreatePodcast(&podcast); err != nil {
		t.Fatal(err)
	}
	item := db.PodcastItem{
		PodcastID:      podcast.ID,
		Title:          "Real title",
		PubDate:        time.Date(2024, 3, 15, 12, 0, 0, 0, time.UTC),
		FileURL:        "http://127.0.0.1:1/episode.mp3",
		DownloadStatus: db.Downloaded,
		DownloadPath:   path,
	}
	if err := db.CreatePodcastItem(&item); err != nil {
		t.Fatal(err)
	}

	db.Lock("DownloadMissingEpisodes", 120)
	locked := postRetag(t)
	if locked.Code != http.StatusConflict {
		t.Fatalf("status = %d body = %s", locked.Code, locked.Body.Bytes())
	}
	if title := mp3Title(t, path); title != "" {
		t.Fatalf("title = %q", title)
	}

	db.Unlock("DownloadMissingEpisodes")
	started := postRetag(t)
	if started.Code != http.StatusAccepted {
		t.Fatalf("status = %d body = %s", started.Code, started.Body.Bytes())
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if mp3Title(t, path) == "Real title" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("episode was not tagged")
		}
		time.Sleep(20 * time.Millisecond)
	}
	item = mustPodcastItem(t, item.ID)
	if item.DownloadPath != path || item.DownloadStatus != db.Downloaded {
		t.Fatalf("status=%d path=%q", item.DownloadStatus, item.DownloadPath)
	}
}

func postRetag(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/settings/retag", nil)
	RetagDownloadedEpisodes(ctx)
	return recorder
}

func mp3Title(t *testing.T, path string) string {
	t.Helper()
	tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tag.Close()
	return tag.Title()
}

func mustPodcastItem(t *testing.T, id string) db.PodcastItem {
	t.Helper()
	var item db.PodcastItem
	if err := db.GetPodcastItemById(id, &item); err != nil {
		t.Fatal(err)
	}
	return item
}
