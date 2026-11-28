package db

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestTryLockAllowsOneHolder(t *testing.T) {
	setupDBTest(t)

	Lock("DownloadMissingEpisodes", 120)
	ok, err := TryLock("DownloadMissingEpisodes", 120)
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
	ok, err = TryLock("DownloadMissingEpisodes", 120)
	if err != nil || !ok {
		t.Fatalf("relock ok=%v err=%v", ok, err)
	}
	ok, err = TryLock("DownloadMissingEpisodes", 120)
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
			ok, err := TryLock("race", 120)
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
