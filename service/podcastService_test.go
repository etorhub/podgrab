package service

import (
	"os"
	"path"
	"testing"
	"time"

	"github.com/etorhub/podgrab/db"
	"github.com/etorhub/podgrab/model"
)

func TestUnmarshalXMLAcceptsISO88591(t *testing.T) {
	// Café español: niño — bytes that differ from UTF-8 (é=E9, ñ=F1).
	body := []byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n" +
		"<rss version=\"2.0\"><channel><title>Caf\xe9 espa\xf1ol: ni\xf1o</title>" +
		"<description>Descripci\xf3n</description></channel></rss>")

	var response model.PodcastData
	if err := unmarshalXML(body, &response); err != nil {
		t.Fatal(err)
	}
	if response.Channel.Title != "Café español: niño" {
		t.Fatalf("title = %q", response.Channel.Title)
	}
	if response.Channel.Description != "Descripción" {
		t.Fatalf("description = %q", response.Channel.Description)
	}
}

func TestUnmarshalXMLAcceptsWindows1252(t *testing.T) {
	// Euro sign is 0x80 in windows-1252 and is not a valid ISO-8859-1 character.
	body := []byte("<?xml version=\"1.0\" encoding=\"windows-1252\"?>\n" +
		"<rss version=\"2.0\"><channel><title>Precio: 5\x80</title></channel></rss>")

	var response model.PodcastData
	if err := unmarshalXML(body, &response); err != nil {
		t.Fatal(err)
	}
	if response.Channel.Title != "Precio: 5€" {
		t.Fatalf("title = %q", response.Channel.Title)
	}
}

func TestUnmarshalXMLStillAcceptsUTF8(t *testing.T) {
	body := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Café español</title></channel></rss>`)

	var response model.PodcastData
	if err := unmarshalXML(body, &response); err != nil {
		t.Fatal(err)
	}
	if response.Channel.Title != "Café español" {
		t.Fatalf("title = %q", response.Channel.Title)
	}
}

func TestParseOpmlAcceptsISO88591(t *testing.T) {
	content := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n" +
		"<opml version=\"2.0\"><body><outline text=\"Ni\xf1os\" xmlUrl=\"https://example.com/feed.xml\"/></body></opml>"

	parsed, err := ParseOpml(content)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Body.Outline) != 1 {
		t.Fatalf("outlines = %d", len(parsed.Body.Outline))
	}
	if parsed.Body.Outline[0].AttrText != "Niños" {
		t.Fatalf("text = %q", parsed.Body.Outline[0].AttrText)
	}
}

func TestDeletePodcast(t *testing.T) {
	t.Run("keep files", func(t *testing.T) {
		useTempLibrary(t)
		podcast, dir := createShow(t, "Keep Files Show", "episode.mp3", "episode.jpg")

		if err := DeletePodcast(podcast.ID, false); err != nil {
			t.Fatal(err)
		}

		assertPodcastGone(t, podcast.ID)
		for _, name := range []string{"episode.mp3", "episode.jpg", "folder.jpg", "transcript.txt"} {
			assertExists(t, path.Join(dir, name))
		}
	})

	t.Run("delete files", func(t *testing.T) {
		useTempLibrary(t)
		podcast, dir := createShow(t, "Delete Files Show", "episode.mp3", "episode.jpg")

		if err := DeletePodcast(podcast.ID, true); err != nil {
			t.Fatal(err)
		}

		assertPodcastGone(t, podcast.ID)
		assertGone(t, dir)
	})

	t.Run("shared directory", func(t *testing.T) {
		useTempLibrary(t)
		// ":" is sanitized to "-", so these titles used to share one show directory.
		// A library that already has both shows there keeps that directory.
		removedTitle := "Night: Vale"
		keptTitle := "Night- Vale"
		if cleanFileName(removedTitle) != cleanFileName(keptTitle) {
			t.Fatalf("titles do not share a directory: %q vs %q", cleanFileName(removedTitle), cleanFileName(keptTitle))
		}

		removed := insertPodcast(t, removedTitle, "https://example.com/feeds/removed")
		kept := insertPodcast(t, keptTitle, "https://example.com/feeds/kept")
		dir := path.Join(os.Getenv("DATA"), showDirectoryName(removed.Title, removed.ID))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeEpisode(t, removed, dir, "removed.mp3", "removed.jpg")
		writeEpisode(t, kept, dir, "kept.mp3", "kept.jpg")
		for _, name := range []string{"folder.jpg", "transcript.txt"} {
			if err := os.WriteFile(path.Join(dir, name), []byte("kept"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if podcastDirectory(removed.Title, removed.ID) != dir || podcastDirectory(kept.Title, kept.ID) != dir {
			t.Fatalf("existing shared directory was split: %s and %s", podcastDirectory(removed.Title, removed.ID), podcastDirectory(kept.Title, kept.ID))
		}

		if err := DeletePodcast(removed.ID, true); err != nil {
			t.Fatal(err)
		}

		assertPodcastGone(t, removed.ID)
		var still db.Podcast
		if err := db.GetPodcastById(kept.ID, &still); err != nil {
			t.Fatal(err)
		}
		assertExists(t, dir)
		assertGone(t, path.Join(dir, "removed.mp3"))
		assertGone(t, path.Join(dir, "removed.jpg"))
		for _, name := range []string{"kept.mp3", "kept.jpg", "folder.jpg", "transcript.txt"} {
			assertExists(t, path.Join(dir, name))
		}
	})
}

func TestSameTitleUsesSeparateDirectories(t *testing.T) {
	useTempLibrary(t)

	first := insertPodcast(t, "Quietly Yours", "https://example.com/feeds/quietly-1")
	if err := db.DB.Model(&first).Update("CreatedAt", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	second := insertPodcast(t, "Quietly Yours", "https://example.com/feeds/quietly-2")

	firstDir := createDataFolderIfNotExists(first.Title, first.ID)
	if path.Base(firstDir) != "Quietly Yours" {
		t.Fatalf("first directory = %q", path.Base(firstDir))
	}
	suffix := second.ID
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	wantSecond := "Quietly Yours-" + suffix
	secondDir := createDataFolderIfNotExists(second.Title, second.ID)
	if path.Base(secondDir) != wantSecond {
		t.Fatalf("second directory = %q, want %q", path.Base(secondDir), wantSecond)
	}

	cover := path.Join(firstDir, "folder.jpg")
	if err := os.WriteFile(cover, []byte("first-cover"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CreateNfoFile(&first); err != nil {
		t.Fatal(err)
	}
	if err := CreateNfoFile(&second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path.Join(firstDir, "album.nfo")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path.Join(secondDir, "album.nfo")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path.Join(secondDir, "folder.jpg"), []byte("second-cover"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(cover)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "first-cover" {
		t.Fatalf("first cover = %q", body)
	}

	// The directory on disk is what a restart uses. There is no in-memory cache.
	if again := podcastDirectory(first.Title, first.ID); again != firstDir {
		t.Fatalf("first after lookup = %s, want %s", again, firstDir)
	}
	if again := podcastDirectory(second.Title, second.ID); again != secondDir {
		t.Fatalf("second after lookup = %s, want %s", again, secondDir)
	}

	if err := DeletePodcast(second.ID, true); err != nil {
		t.Fatal(err)
	}
	assertPodcastGone(t, second.ID)
	assertExists(t, firstDir)
	assertExists(t, cover)
	assertExists(t, path.Join(firstDir, "album.nfo"))
	assertGone(t, secondDir)
}

func useTempLibrary(t *testing.T) {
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

func insertPodcast(t *testing.T, title, feed string) db.Podcast {
	t.Helper()
	podcast := db.Podcast{
		Title:   title,
		URL:     feed,
		Summary: "summary",
		Author:  "author",
	}
	if err := db.DB.Create(&podcast).Error; err != nil {
		t.Fatal(err)
	}
	return podcast
}

func writeEpisode(t *testing.T, podcast db.Podcast, dir, audioName, imageName string) {
	t.Helper()
	audio := path.Join(dir, audioName)
	image := path.Join(dir, imageName)
	for _, file := range []string{audio, image} {
		if err := os.WriteFile(file, []byte("kept"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	item := db.PodcastItem{
		PodcastID:      podcast.ID,
		Title:          "Episode 1",
		PubDate:        time.Now(),
		FileURL:        "https://example.com/" + audioName,
		GUID:           podcast.ID + "-" + audioName,
		DownloadPath:   audio,
		LocalImage:     image,
		DownloadStatus: db.Downloaded,
	}
	if err := db.DB.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
}

func createShow(t *testing.T, title string, audioName string, imageName string) (db.Podcast, string) {
	t.Helper()
	podcast := insertPodcast(t, title, "https://example.com/feeds/"+title)

	dir := podcastDirectory(title, podcast.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	audio := path.Join(dir, audioName)
	image := path.Join(dir, imageName)
	for _, file := range []string{audio, image, path.Join(dir, "folder.jpg"), path.Join(dir, "transcript.txt")} {
		if err := os.WriteFile(file, []byte("kept"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	item := db.PodcastItem{
		PodcastID:      podcast.ID,
		Title:          "Episode 1",
		PubDate:        time.Now(),
		FileURL:        "https://example.com/" + audioName,
		GUID:           title + "-" + audioName,
		DownloadPath:   audio,
		LocalImage:     image,
		DownloadStatus: db.Downloaded,
	}
	if err := db.DB.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	return podcast, dir
}

func assertPodcastGone(t *testing.T, id string) {
	t.Helper()
	var podcast db.Podcast
	if err := db.GetPodcastById(id, &podcast); err == nil {
		t.Fatalf("podcast %s still present", id)
	}
	var items []db.PodcastItem
	if err := db.GetAllPodcastItemsByPodcastId(id, &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("episode rows = %d", len(items))
	}
}

func assertExists(t *testing.T, file string) {
	t.Helper()
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
}

func assertGone(t *testing.T, file string) {
	t.Helper()
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("%s still present: %v", file, err)
	}
}
