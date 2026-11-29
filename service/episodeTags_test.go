package service

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/akhilrex/podgrab/db"
	"github.com/bogem/id3v2/v2"
)

func TestDownloadTagsEpisodesAsOneShow(t *testing.T) {
	setupServiceTest(t)
	cover := tinyJPEG(t)
	const audio = "episode-audio"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(audio))
	}))
	t.Cleanup(srv.Close)

	podcast := db.Podcast{Title: "The Show", Author: "Guest Name", URL: "https://example.com/show"}
	if err := db.CreatePodcast(&podcast); err != nil {
		t.Fatal(err)
	}
	dir := podcastDirectory(podcast.Title, podcast.ID)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "folder.jpg"), cover, 0644); err != nil {
		t.Fatal(err)
	}

	older := addShowEpisode(t, podcast.ID, "Real title", srv.URL+"/one.mp3", time.Date(2020, 1, 2, 15, 0, 0, 0, time.UTC))
	newer := addShowEpisode(t, podcast.ID, "Later title", srv.URL+"/two.mp3", time.Date(2024, 3, 15, 15, 0, 0, 0, time.UTC))
	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}

	older = mustItem(t, older.ID)
	newer = mustItem(t, newer.ID)
	first := readEpisodeTag(t, older.DownloadPath)
	second := readEpisodeTag(t, newer.DownloadPath)
	if first.album != "The Show" || first.albumArtist != "The Show" || first.artist != "The Show" {
		t.Fatalf("first identity = %+v", first)
	}
	if second.album != first.album || second.albumArtist != first.albumArtist || second.artist != first.artist {
		t.Fatalf("second identity = %+v", second)
	}
	if first.title != "Real title" || first.date != "" || first.track != "2" {
		t.Fatalf("older = %+v", first)
	}
	if second.title != "Later title" || second.date != "" || second.track != "1" {
		t.Fatalf("newer = %+v", second)
	}
	if first.genre != "Podcast" || second.genre != "Podcast" {
		t.Fatalf("genres %q %q", first.genre, second.genre)
	}
	if !bytes.Equal(first.picture, cover) || !bytes.Equal(second.picture, cover) {
		t.Fatal("cover was not embedded")
	}
	assertAudioSuffix(t, older.DownloadPath, audio)
	assertAudioSuffix(t, newer.DownloadPath, audio)
}

func TestDownloadSingleEpisodeTagsWithoutCover(t *testing.T) {
	setupServiceTest(t)
	const audio = "single-audio"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(audio))
	}))
	t.Cleanup(srv.Close)

	podcast := db.Podcast{Title: "Solo Show", Author: "Someone Else", URL: "https://example.com/solo"}
	if err := db.CreatePodcast(&podcast); err != nil {
		t.Fatal(err)
	}
	item := addShowEpisode(t, podcast.ID, "Solo title", srv.URL+"/solo.mp3", time.Date(2021, 6, 1, 12, 0, 0, 0, time.UTC))
	if err := DownloadSingleEpisode(item.ID); err != nil {
		t.Fatal(err)
	}
	item = mustItem(t, item.ID)
	if item.DownloadStatus != db.Downloaded {
		t.Fatalf("status=%d", item.DownloadStatus)
	}
	got := readEpisodeTag(t, item.DownloadPath)
	if got.title != "Solo title" || got.album != "Solo Show" || got.artist != "Solo Show" || got.albumArtist != "Solo Show" {
		t.Fatalf("tag = %+v", got)
	}
	if got.date != "" || got.track != "1" || got.genre != "Podcast" {
		t.Fatalf("tag = %+v", got)
	}
	if got.picture != nil {
		t.Fatalf("picture = %d bytes", len(got.picture))
	}
	assertAudioSuffix(t, item.DownloadPath, audio)
}

func TestRetagDownloadedEpisodesDoesNotDownload(t *testing.T) {
	setupServiceTest(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Error(w, "no", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	podcast := db.Podcast{Title: "The Show", Author: "Guest Name", URL: "https://example.com/show"}
	if err := db.CreatePodcast(&podcast); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "episode.mp3")
	if err := os.WriteFile(path, []byte("already-on-disk"), 0644); err != nil {
		t.Fatal(err)
	}
	seedArtist(t, path, "Various Artists")
	item := db.PodcastItem{
		PodcastID:      podcast.ID,
		Title:          "Real title",
		FileURL:        srv.URL + "/episode.mp3",
		PubDate:        time.Date(2024, 3, 15, 12, 0, 0, 0, time.UTC),
		DownloadStatus: db.Downloaded,
		DownloadPath:   path,
	}
	if err := db.CreatePodcastItem(&item); err != nil {
		t.Fatal(err)
	}
	skipped := db.PodcastItem{
		PodcastID:      podcast.ID,
		Title:          "No file",
		FileURL:        srv.URL + "/missing.mp3",
		DownloadStatus: db.Downloaded,
	}
	if err := db.CreatePodcastItem(&skipped); err != nil {
		t.Fatal(err)
	}
	badPath := filepath.Join(t.TempDir(), "bad.m4a")
	if err := os.WriteFile(badPath, []byte("not-an-mp4"), 0644); err != nil {
		t.Fatal(err)
	}
	bad := db.PodcastItem{
		PodcastID:      podcast.ID,
		Title:          "Bad",
		FileURL:        srv.URL + "/bad.m4a",
		DownloadStatus: db.Downloaded,
		DownloadPath:   badPath,
	}
	if err := db.CreatePodcastItem(&bad); err != nil {
		t.Fatal(err)
	}

	retagDownloadedEpisodes(context.Background())

	if hits != 0 {
		t.Fatalf("downloads = %d", hits)
	}
	item = mustItem(t, item.ID)
	if item.DownloadStatus != db.Downloaded || item.DownloadPath != path {
		t.Fatalf("status=%d path=%q", item.DownloadStatus, item.DownloadPath)
	}
	got := readEpisodeTag(t, path)
	if got.title != "Real title" || got.album != "The Show" || got.artist != "The Show" || got.albumArtist != "The Show" {
		t.Fatalf("tag = %+v", got)
	}
	if got.date != "" || got.genre != "Podcast" {
		t.Fatalf("tag = %+v", got)
	}
	bad = mustItem(t, bad.ID)
	if bad.DownloadStatus != db.Downloaded || bad.DownloadPath != badPath {
		t.Fatalf("bad status=%d path=%q", bad.DownloadStatus, bad.DownloadPath)
	}
	badData, err := os.ReadFile(badPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(badData) != "not-an-mp4" {
		t.Fatalf("bad body = %q", badData)
	}
	assertAudioSuffix(t, path, "already-on-disk")
}

func TestStartRetagRespectsDownloadLock(t *testing.T) {
	setupServiceTest(t)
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
		DownloadStatus: db.Downloaded,
		DownloadPath:   path,
	}
	if err := db.CreatePodcastItem(&item); err != nil {
		t.Fatal(err)
	}
	db.Lock(downloadMissingEpisodesJob, 120)
	if err := StartRetagDownloadedEpisodes(); !errors.Is(err, ErrRetagBusy) {
		t.Fatalf("err = %v", err)
	}
	if got := readEpisodeTag(t, path); got.title != "" {
		t.Fatalf("title = %q", got.title)
	}
}

func TestPlexShowIsOneArtist(t *testing.T) {
	if got := plexShowName(&db.Podcast{Title: " La Ruina ", Author: "Various Artists"}); got != "La Ruina" {
		t.Fatalf("name = %q", got)
	}
}

func TestNewerEpisodeSortsFirst(t *testing.T) {
	setupServiceTest(t)
	const audio = "episode-audio"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(audio))
	}))
	t.Cleanup(srv.Close)

	podcast := db.Podcast{Title: "The Show", Author: "Ada", URL: "https://example.com/show"}
	if err := db.CreatePodcast(&podcast); err != nil {
		t.Fatal(err)
	}
	older := addShowEpisode(t, podcast.ID, "Older", srv.URL+"/older.mp3", time.Date(2020, 1, 2, 15, 0, 0, 0, time.UTC))
	if err := DownloadSingleEpisode(older.ID); err != nil {
		t.Fatal(err)
	}
	older = mustItem(t, older.ID)
	if got := readEpisodeTag(t, older.DownloadPath); got.track != "1" || got.artist != "The Show" || got.album != "The Show" {
		t.Fatalf("first download = %+v", got)
	}

	newer := addShowEpisode(t, podcast.ID, "Newer", srv.URL+"/newer.mp3", time.Date(2024, 3, 15, 15, 0, 0, 0, time.UTC))
	if err := DownloadSingleEpisode(newer.ID); err != nil {
		t.Fatal(err)
	}
	older = mustItem(t, older.ID)
	newer = mustItem(t, newer.ID)
	oldTag := readEpisodeTag(t, older.DownloadPath)
	newTag := readEpisodeTag(t, newer.DownloadPath)
	if oldTag.track != "2" || newTag.track != "1" {
		t.Fatalf("older track=%s newer track=%s", oldTag.track, newTag.track)
	}
	if oldTag.date != "" || newTag.date != "" {
		t.Fatalf("dates %q %q", oldTag.date, newTag.date)
	}
	if oldTag.title != "Older" || newTag.title != "Newer" || oldTag.artist != "The Show" || newTag.album != "The Show" {
		t.Fatalf("older=%+v newer=%+v", oldTag, newTag)
	}
}

func TestDownloadKeepsUntaggableFile(t *testing.T) {
	setupServiceTest(t)
	const oggBody = "ogg-bytes"
	const m4aBody = "not-an-mp4"
	mux := http.NewServeMux()
	mux.HandleFunc("/episode.ogg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/ogg")
		w.Write([]byte(oggBody))
	})
	mux.HandleFunc("/episode.m4a", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		w.Write([]byte(m4aBody))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	ogg := addEpisode(t, "Ogg Show", "Ogg", srv.URL+"/episode.ogg", db.NotDownloaded, "")
	bad := addEpisode(t, "Bad Show", "Bad", srv.URL+"/episode.m4a", db.NotDownloaded, "")
	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}

	ogg = mustItem(t, ogg.ID)
	bad = mustItem(t, bad.ID)
	if ogg.DownloadStatus != db.Downloaded || ogg.DownloadPath == "" {
		t.Fatalf("ogg status=%d path=%q", ogg.DownloadStatus, ogg.DownloadPath)
	}
	if bad.DownloadStatus != db.Downloaded || bad.DownloadPath == "" {
		t.Fatalf("m4a status=%d path=%q", bad.DownloadStatus, bad.DownloadPath)
	}
	oggData, err := os.ReadFile(ogg.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(oggData) != oggBody {
		t.Fatalf("ogg body = %q", oggData)
	}
	m4aData, err := os.ReadFile(bad.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(m4aData) != m4aBody {
		t.Fatalf("m4a body = %q", m4aData)
	}
}

func addShowEpisode(t *testing.T, podcastID, title, fileURL string, pub time.Time) db.PodcastItem {
	t.Helper()
	item := db.PodcastItem{
		PodcastID:      podcastID,
		Title:          title,
		FileURL:        fileURL,
		PubDate:        pub,
		DownloadStatus: db.NotDownloaded,
	}
	if err := db.CreatePodcastItem(&item); err != nil {
		t.Fatal(err)
	}
	return item
}

type episodeTag struct {
	title       string
	album       string
	albumArtist string
	artist      string
	date        string
	track       string
	genre       string
	picture     []byte
}

func seedArtist(t *testing.T, path, artist string) {
	t.Helper()
	tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tag.Close()
	tag.SetArtist(artist)
	tag.SetAlbum("Wrong album")
	if err := tag.Save(); err != nil {
		t.Fatal(err)
	}
}

func readEpisodeTag(t *testing.T, path string) episodeTag {
	t.Helper()
	tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tag.Close()
	got := episodeTag{
		title:       tag.Title(),
		album:       tag.Album(),
		albumArtist: tag.GetTextFrame("TPE2").Text,
		artist:      tag.Artist(),
		date:        tag.GetTextFrame("TDRC").Text,
		track:       tag.GetTextFrame("TRCK").Text,
		genre:       tag.Genre(),
	}
	if frames := tag.GetFrames("APIC"); len(frames) > 0 {
		got.picture = frames[0].(id3v2.PictureFrame).Picture
	}
	return got
}

func assertAudioSuffix(t *testing.T, path, body string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, []byte(body)) {
		t.Fatalf("audio payload missing from %s", path)
	}
}

func tinyJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
