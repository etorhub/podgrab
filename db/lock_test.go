package db

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTryLockAllowsOneHolder(t *testing.T) {
	setupDBTest(t)

	Lock("DownloadMissingEpisodes", 120)
	_, ok, err := TryLock("DownloadMissingEpisodes", 120)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("acquired a lock that was already held")
	}

	Unlock("DownloadMissingEpisodes")
	if GetLock("DownloadMissingEpisodes").IsLocked() {
		t.Fatal("unlock left the job locked")
	}
	_, ok, err = TryLock("DownloadMissingEpisodes", 120)
	if err != nil || !ok {
		t.Fatalf("relock ok=%v err=%v", ok, err)
	}
	_, ok, err = TryLock("DownloadMissingEpisodes", 120)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("second acquire succeeded")
	}
}

func TestTryLockHasOneWinner(t *testing.T) {
	setupDBTest(t)

	const racers = 8
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, ok, err := TryLock("race", 120)
			if err != nil {
				t.Error(err)
				return
			}
			if ok {
				wins.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("wins = %d", wins.Load())
	}
}

func TestExpiredLockCanBeTakenWithoutClearingTheNewHolder(t *testing.T) {
	setupDBTest(t)
	stale := JobLock{
		Name:     "DownloadMissingEpisodes",
		Date:     time.Now().Add(-3 * time.Hour),
		Duration: 120,
		Token:    "dead",
	}
	if err := DB.Create(&stale).Error; err != nil {
		t.Fatal(err)
	}
	token, ok, err := TryLock("DownloadMissingEpisodes", 120)
	if err != nil || !ok || token == "" || token == "dead" {
		t.Fatalf("take expired lock token=%q ok=%v err=%v", token, ok, err)
	}
	UnlockToken("DownloadMissingEpisodes", "dead")
	if !GetLock("DownloadMissingEpisodes").IsLocked() {
		t.Fatal("the expired holder cleared the new lock")
	}
	UnlockToken("DownloadMissingEpisodes", token)
	if GetLock("DownloadMissingEpisodes").IsLocked() {
		t.Fatal("holder did not release the lock")
	}
}

func TestUnlockLeavesATokenLease(t *testing.T) {
	setupDBTest(t)
	token, ok, err := TryLock("DownloadMissingEpisodes", 120)
	if err != nil || !ok {
		t.Fatal(err, ok)
	}
	Unlock("DownloadMissingEpisodes")
	if !GetLock("DownloadMissingEpisodes").IsLocked() {
		t.Fatal("Unlock cleared a token lease")
	}
	UnlockToken("DownloadMissingEpisodes", token)
	if GetLock("DownloadMissingEpisodes").IsLocked() {
		t.Fatal("holder did not release the lock")
	}
}

func TestEpisodeNumbersStayUniqueWhenDatesMatch(t *testing.T) {
	setupDBTest(t)
	podcast := Podcast{Title: "The Show", URL: "https://example.com/show"}
	if err := CreatePodcast(&podcast); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2024, 3, 15, 12, 0, 0, 0, time.UTC)
	first := PodcastItem{PodcastID: podcast.ID, Title: "One", PubDate: when}
	second := PodcastItem{PodcastID: podcast.ID, Title: "Two", PubDate: when}
	if err := CreatePodcastItem(&first); err != nil {
		t.Fatal(err)
	}
	if err := CreatePodcastItem(&second); err != nil {
		t.Fatal(err)
	}
	firstNumber, err := GetEpisodeNumber(first.ID, podcast.ID)
	if err != nil {
		t.Fatal(err)
	}
	secondNumber, err := GetEpisodeNumber(second.ID, podcast.ID)
	if err != nil {
		t.Fatal(err)
	}
	if firstNumber == secondNumber || firstNumber < 1 || secondNumber < 1 {
		t.Fatalf("numbers = %d and %d", firstNumber, secondNumber)
	}
	latest, err := GetPlexTrackNumber(second.ID, podcast.ID)
	if err != nil {
		t.Fatal(err)
	}
	earliest, err := GetPlexTrackNumber(first.ID, podcast.ID)
	if err != nil {
		t.Fatal(err)
	}
	if earliest != 3-firstNumber || latest != 3-secondNumber {
		t.Fatalf("plex tracks latest=%d earliest=%d numbers=%d %d", latest, earliest, firstNumber, secondNumber)
	}
}

func setupDBTest(t *testing.T) {
	t.Helper()
	t.Setenv("CONFIG", t.TempDir())
	database, err := Init()
	if err != nil {
		t.Fatal(err)
	}
	Migrate()
	t.Cleanup(func() {
		sqlDB, err := database.DB()
		if err == nil {
			sqlDB.Close()
		}
	})
}
