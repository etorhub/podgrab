package db

import (
	"testing"
	"time"
)

func TestGetAllPodcastItemsWithoutImageIncludesNullAndEmpty(t *testing.T) {
	setupDBTest(t)

	podcast := Podcast{Title: "Quiet Hour", URL: "https://example.com/quiet"}
	if err := CreatePodcast(&podcast); err != nil {
		t.Fatal(err)
	}

	older := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	newer := older.Add(time.Hour)
	empty := imageEpisode(t, podcast.ID, "empty", "https://cdn.example/empty.jpg", "", Downloaded, older)
	missing := imageEpisode(t, podcast.ID, "null", "https://cdn.example/null.jpg", "", Downloaded, newer)
	if err := DB.Exec("UPDATE podcast_items SET local_image = NULL WHERE id = ?", missing.ID).Error; err != nil {
		t.Fatal(err)
	}
	imageEpisode(t, podcast.ID, "saved", "https://cdn.example/saved.jpg", "/data/saved.jpg", Downloaded, newer.Add(time.Hour))
	imageEpisode(t, podcast.ID, "no-url", "", "", Downloaded, newer.Add(2*time.Hour))
	imageEpisode(t, podcast.ID, "pending", "https://cdn.example/pending.jpg", "", NotDownloaded, newer.Add(3*time.Hour))

	if got := storedLocalImage(t, missing.ID); got != nil {
		t.Fatalf("null local_image = %q", *got)
	}
	if got := storedLocalImage(t, empty.ID); got == nil || *got != "" {
		t.Fatalf("empty local_image = %v", got)
	}

	items, err := GetAllPodcastItemsWithoutImage()
	if err != nil {
		t.Fatal(err)
	}
	if items == nil {
		t.Fatal("nil result")
	}
	if len(*items) != 2 {
		t.Fatalf("count = %d", len(*items))
	}
	if (*items)[0].ID != missing.ID || (*items)[1].ID != empty.ID {
		t.Fatalf("order = %q, %q", (*items)[0].Title, (*items)[1].Title)
	}
	if (*items)[0].Podcast.ID != podcast.ID {
		t.Fatalf("podcast id = %q", (*items)[0].Podcast.ID)
	}
}

func imageEpisode(t *testing.T, podcastID, title, image, localImage string, status DownloadStatus, created time.Time) PodcastItem {
	t.Helper()
	item := PodcastItem{
		PodcastID:      podcastID,
		Title:          title,
		Image:          image,
		LocalImage:     localImage,
		DownloadStatus: status,
		PubDate:        created,
		FileURL:        "https://cdn.example/" + title + ".mp3",
		GUID:           title,
	}
	item.CreatedAt = created
	if err := CreatePodcastItem(&item); err != nil {
		t.Fatal(err)
	}
	if err := DB.Exec("UPDATE podcast_items SET created_at = ? WHERE id = ?", created, item.ID).Error; err != nil {
		t.Fatal(err)
	}
	return item
}

func storedLocalImage(t *testing.T, id string) *string {
	t.Helper()
	var stored *string
	row := DB.Raw("SELECT local_image FROM podcast_items WHERE id = ?", id).Row()
	if err := row.Scan(&stored); err != nil {
		t.Fatal(err)
	}
	return stored
}
