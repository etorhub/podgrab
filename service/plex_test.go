package service

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akhilrex/podgrab/db"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func setPlexSettings(t *testing.T, baseURL, token, section string) {
	t.Helper()
	setting := db.GetOrCreateSetting()
	setting.PlexBaseURL = baseURL
	setting.PlexToken = token
	setting.PlexSectionID = section
	setting.MaxDownloadConcurrency = 1
	if err := db.UpdateSettings(setting); err != nil {
		t.Fatal(err)
	}
}

func capturePlexLogs(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zapcore.DebugLevel)
	previous := Logger
	Logger = zap.New(core).Sugar()
	t.Cleanup(func() { Logger = previous })
	return logs
}

func assertLogHidesToken(t *testing.T, logs *observer.ObservedLogs, token string) {
	t.Helper()
	if token == "" {
		return
	}
	for _, entry := range logs.All() {
		text := entry.Message
		for _, field := range entry.Context {
			text += " " + field.Key + "=" + fieldText(field)
		}
		if strings.Contains(text, token) {
			t.Fatalf("log contains the Plex token: %s", text)
		}
	}
}

func fieldText(field zapcore.Field) string {
	switch field.Type {
	case zapcore.StringType:
		return field.String
	case zapcore.ErrorType:
		if err, ok := field.Interface.(error); ok && err != nil {
			return err.Error()
		}
	}
	if field.Interface != nil {
		return fmt.Sprint(field.Interface)
	}
	return field.String
}

type recordedPlex struct {
	mu   sync.Mutex
	reqs []recordedRequest
}

type recordedRequest struct {
	method string
	path   string
	query  string
	token  string
}

func (r *recordedPlex) snapshot() []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]recordedRequest, len(r.reqs))
	copy(out, r.reqs)
	return out
}

func newPlexServer(t *testing.T, status int) (*httptest.Server, *recordedPlex) {
	t.Helper()
	recorded := &recordedPlex{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorded.mu.Lock()
		recorded.reqs = append(recorded.reqs, recordedRequest{
			method: r.Method,
			path:   r.URL.Path,
			query:  r.URL.RawQuery,
			token:  r.Header.Get("X-Plex-Token"),
		})
		recorded.mu.Unlock()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(srv.Close)
	return srv, recorded
}

func audioServer(t *testing.T, paths map[string]int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code, ok := paths[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if code != http.StatusOK {
			http.Error(w, "no", code)
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("audio-bytes"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestUpdateSettingsStoresPlexFields(t *testing.T) {
	setupServiceTest(t)
	if err := UpdateSettings(true, 5, true, false, false, false, false, false, false, "", 1, "",
		" http://plex:32400/ ", " secret-token ", " 12 "); err != nil {
		t.Fatal(err)
	}
	setting := db.GetOrCreateSetting()
	if setting.PlexBaseURL != "http://plex:32400" || setting.PlexToken != "secret-token" || setting.PlexSectionID != "12" {
		t.Fatalf("stored base=%q token=%q section=%q", setting.PlexBaseURL, setting.PlexToken, setting.PlexSectionID)
	}
}

func TestPlexRefreshSkippedWhenUnset(t *testing.T) {
	setupServiceTest(t)
	logs := capturePlexLogs(t)
	calls := 0
	previous := plexHTTPClient
	plexHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		t.Errorf("unexpected Plex request %s", r.URL.Redacted())
		return nil, io.EOF
	})}
	t.Cleanup(func() { plexHTTPClient = previous })

	audio := audioServer(t, map[string]int{"/ok.mp3": http.StatusOK})
	item := addEpisode(t, "Quiet Show", "Episode", audio.URL+"/ok.mp3", db.NotDownloaded, "")
	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}
	item = mustItem(t, item.ID)
	if item.DownloadStatus != db.Downloaded {
		t.Fatalf("status=%d", item.DownloadStatus)
	}
	if calls != 0 {
		t.Fatalf("plex calls = %d", calls)
	}
	assertLogHidesToken(t, logs, "unused-token")
}

func TestPlexRefreshAfterSavedBatch(t *testing.T) {
	setupServiceTest(t)
	const token = "batch-plex-token"
	logs := capturePlexLogs(t)
	plex, recorded := newPlexServer(t, http.StatusOK)
	setPlexSettings(t, plex.URL+"/", token, "7")

	audio := audioServer(t, map[string]int{
		"/ok.mp3":      http.StatusOK,
		"/also.mp3":    http.StatusOK,
		"/missing.mp3": http.StatusNotFound,
	})
	saved := addEpisode(t, "Saved Show", "Saved", audio.URL+"/ok.mp3", db.NotDownloaded, "")
	also := addEpisode(t, "Saved Show", "Also", audio.URL+"/also.mp3", db.NotDownloaded, "")
	failed := addEpisode(t, "Failed Show", "Failed", audio.URL+"/missing.mp3", db.NotDownloaded, "")

	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}
	saved = mustItem(t, saved.ID)
	if saved.DownloadStatus != db.Downloaded {
		t.Fatalf("saved status=%d", saved.DownloadStatus)
	}
	also = mustItem(t, also.ID)
	if also.DownloadStatus != db.Downloaded {
		t.Fatalf("second status=%d", also.DownloadStatus)
	}
	failed = mustItem(t, failed.ID)
	if failed.DownloadStatus != db.NotDownloaded {
		t.Fatalf("failed status=%d", failed.DownloadStatus)
	}

	reqs := recorded.snapshot()
	if len(reqs) != 1 {
		t.Fatalf("refresh requests = %d", len(reqs))
	}
	if reqs[0].method != http.MethodGet || reqs[0].path != "/library/sections/7/refresh" {
		t.Fatalf("request = %s %s", reqs[0].method, reqs[0].path)
	}
	if reqs[0].token != token {
		t.Fatalf("token header = %q", reqs[0].token)
	}
	if reqs[0].query != "force=1" || strings.Contains(reqs[0].query, token) {
		t.Fatalf("query = %q", reqs[0].query)
	}
	assertLogHidesToken(t, logs, token)
}

func TestPlexRefreshSkippedWhenBatchSavesNothing(t *testing.T) {
	setupServiceTest(t)
	const token = "nothing-saved-token"
	logs := capturePlexLogs(t)
	plex, recorded := newPlexServer(t, http.StatusOK)
	setPlexSettings(t, plex.URL, token, "3")

	audio := audioServer(t, map[string]int{"/missing.mp3": http.StatusForbidden})
	item := addEpisode(t, "No Save", "No Save", audio.URL+"/missing.mp3", db.NotDownloaded, "")
	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}
	item = mustItem(t, item.ID)
	if item.DownloadStatus != db.NotDownloaded {
		t.Fatalf("status=%d", item.DownloadStatus)
	}
	if len(recorded.snapshot()) != 0 {
		t.Fatalf("refresh requests = %d", len(recorded.snapshot()))
	}
	assertLogHidesToken(t, logs, token)
}

func TestPlexRefreshAfterSingleEpisode(t *testing.T) {
	setupServiceTest(t)
	const token = "single-plex-token"
	logs := capturePlexLogs(t)
	plex, recorded := newPlexServer(t, http.StatusOK)
	setPlexSettings(t, plex.URL, token, "4")

	audio := audioServer(t, map[string]int{
		"/ok.mp3":      http.StatusOK,
		"/missing.mp3": http.StatusBadGateway,
	})
	failed := addEpisode(t, "Single Fail", "Fail", audio.URL+"/missing.mp3", db.NotDownloaded, "")
	if err := DownloadSingleEpisode(failed.ID); err == nil {
		t.Fatal("expected download error")
	}
	if len(recorded.snapshot()) != 0 {
		t.Fatalf("failed download requested a refresh")
	}

	ok := addEpisode(t, "Single OK", "OK", audio.URL+"/ok.mp3", db.NotDownloaded, "")
	if err := DownloadSingleEpisode(ok.ID); err != nil {
		t.Fatal(err)
	}
	ok = mustItem(t, ok.ID)
	if ok.DownloadStatus != db.Downloaded {
		t.Fatalf("status=%d", ok.DownloadStatus)
	}
	reqs := recorded.snapshot()
	if len(reqs) != 1 || reqs[0].path != "/library/sections/4/refresh" || reqs[0].token != token || reqs[0].query != "force=1" || strings.Contains(reqs[0].query, token) {
		t.Fatalf("request = %+v", reqs)
	}
	assertLogHidesToken(t, logs, token)
}

func TestPlexRefreshAfterRetag(t *testing.T) {
	setupServiceTest(t)
	const token = "retag-plex-token"
	logs := capturePlexLogs(t)
	plex, recorded := newPlexServer(t, http.StatusOK)
	setPlexSettings(t, plex.URL, token, "8")

	path := filepath.Join(t.TempDir(), "episode.mp3")
	if err := os.WriteFile(path, []byte("audio"), 0644); err != nil {
		t.Fatal(err)
	}
	addEpisode(t, "Retag Show", "Episode", "https://example.com/episode.mp3", db.Downloaded, path)
	if err := StartRetagDownloadedEpisodes(); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(recorded.snapshot()) == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	reqs := recorded.snapshot()
	if len(reqs) != 1 || reqs[0].path != "/library/sections/8/refresh" || reqs[0].token != token || reqs[0].query != "force=1" || strings.Contains(reqs[0].query, token) {
		t.Fatalf("request = %+v", reqs)
	}
	assertLogHidesToken(t, logs, token)
}

func TestPlexFailureKeepsEpisodeDownloaded(t *testing.T) {
	setupServiceTest(t)
	const token = "failure-plex-token"
	logs := capturePlexLogs(t)

	t.Run("server error", func(t *testing.T) {
		plex, recorded := newPlexServer(t, http.StatusInternalServerError)
		setPlexSettings(t, plex.URL, token, "9")
		audio := audioServer(t, map[string]int{"/ok.mp3": http.StatusOK})
		item := addEpisode(t, "Server Error Show", "Episode", audio.URL+"/ok.mp3", db.NotDownloaded, "")
		if err := DownloadSingleEpisode(item.ID); err != nil {
			t.Fatal(err)
		}
		item = mustItem(t, item.ID)
		if item.DownloadStatus != db.Downloaded || item.DownloadPath == "" {
			t.Fatalf("status=%d path=%q", item.DownloadStatus, item.DownloadPath)
		}
		if len(recorded.snapshot()) != 1 {
			t.Fatalf("refresh requests = %d", len(recorded.snapshot()))
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		ln.Close()
		setPlexSettings(t, "http://"+addr, token, "9")
		audio := audioServer(t, map[string]int{"/ok.mp3": http.StatusOK})
		item := addEpisode(t, "Unreachable Show", "Episode", audio.URL+"/ok.mp3", db.NotDownloaded, "")
		if err := DownloadSingleEpisode(item.ID); err != nil {
			t.Fatal(err)
		}
		item = mustItem(t, item.ID)
		if item.DownloadStatus != db.Downloaded || item.DownloadPath == "" {
			t.Fatalf("status=%d path=%q", item.DownloadStatus, item.DownloadPath)
		}
	})

	assertLogHidesToken(t, logs, token)
}

func TestPlexIncompleteSettingsDoNotRefresh(t *testing.T) {
	setupServiceTest(t)
	const token = "partial-plex-token"
	logs := capturePlexLogs(t)
	plex, recorded := newPlexServer(t, http.StatusOK)
	setPlexSettings(t, plex.URL, token, "")

	audio := audioServer(t, map[string]int{"/ok.mp3": http.StatusOK})
	item := addEpisode(t, "Partial Show", "Episode", audio.URL+"/ok.mp3", db.NotDownloaded, "")
	if err := DownloadMissingEpisodes(); err != nil {
		t.Fatal(err)
	}
	item = mustItem(t, item.ID)
	if item.DownloadStatus != db.Downloaded {
		t.Fatalf("status=%d", item.DownloadStatus)
	}
	if len(recorded.snapshot()) != 0 {
		t.Fatalf("refresh requests = %d", len(recorded.snapshot()))
	}
	found := false
	for _, entry := range logs.All() {
		if entry.Message == "Plex settings are incomplete" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected one incomplete-settings warning")
	}
	assertLogHidesToken(t, logs, token)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
