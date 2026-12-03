package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"

	"github.com/etorhub/podgrab/db"
	"go.uber.org/zap/zaptest/observer"
)

type recordedChown struct {
	path string
	uid  int
	gid  int
}

type chownRecorder struct {
	calls []recordedChown
}

func (r *chownRecorder) install(t *testing.T, fn func(path string, uid, gid int) error) {
	t.Helper()
	previous := chownPath
	chownPath = func(path string, uid, gid int) error {
		r.calls = append(r.calls, recordedChown{path: path, uid: uid, gid: gid})
		if fn != nil {
			return fn(path, uid, gid)
		}
		return nil
	}
	t.Cleanup(func() { chownPath = previous })
}

func unsetEnv(t *testing.T, key string) {
	t.Helper()
	value, ok := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !ok {
			os.Unsetenv(key)
			return
		}
		os.Setenv(key, value)
	})
}

func setOptionalEnv(t *testing.T, key string, value *string) {
	t.Helper()
	if value == nil {
		unsetEnv(t, key)
		return
	}
	t.Setenv(key, *value)
}

func strPtr(value string) *string {
	return &value
}

func joinedLogs(logs *observer.ObservedLogs) string {
	var b strings.Builder
	for _, entry := range logs.All() {
		b.WriteString(entry.Message)
		b.WriteByte('\n')
		for _, field := range entry.Context {
			b.WriteString(field.Key)
			b.WriteByte('=')
			b.WriteString(fieldText(field))
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func assertChowned(t *testing.T, calls []recordedChown, filePath string, uid, gid int) {
	t.Helper()
	for _, call := range calls {
		if call.path == filePath && call.uid == uid && call.gid == gid {
			return
		}
	}
	t.Fatalf("no chown of %s to %d:%d in %+v", filePath, uid, gid, calls)
}

func assertOwnerPair(t *testing.T, calls []recordedChown, uid, gid int) {
	t.Helper()
	if len(calls) == 0 {
		t.Fatal("expected chown to be called")
	}
	for _, call := range calls {
		if call.uid != uid || call.gid != gid {
			t.Fatalf("chown %s used %d:%d, want %d:%d from PUID and PGID", call.path, call.uid, call.gid, uid, gid)
		}
	}
}

func TestChangeOwnershipReadsPUIDAndPGID(t *testing.T) {
	cases := []struct {
		name   string
		puid   *string
		pgid   *string
		uid    string
		pid    string
		wantID bool
	}{
		{name: "neither variable set"},
		{name: "empty strings", puid: strPtr(""), pgid: strPtr("")},
		{name: "uid and pid only", uid: "7", pid: "8"},
		{name: "puid only", puid: strPtr("1000"), uid: "7", pid: "8"},
		{name: "pgid only", pgid: strPtr("100"), uid: "7", pid: "8"},
		{name: "invalid puid", puid: strPtr("abc"), pgid: strPtr("100")},
		{name: "invalid pgid", puid: strPtr("1000"), pgid: strPtr("nope")},
		{name: "both integers", puid: strPtr("1000"), pgid: strPtr("100"), uid: "7", pid: "8", wantID: true},
		{name: "zero is a valid id", puid: strPtr("0"), pgid: strPtr("0"), wantID: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var rec chownRecorder
			rec.install(t, nil)
			var keys []string
			previousEnv := getenv
			getenv = func(key string) string {
				keys = append(keys, key)
				return os.Getenv(key)
			}
			t.Cleanup(func() { getenv = previousEnv })
			setOptionalEnv(t, "PUID", tc.puid)
			setOptionalEnv(t, "PGID", tc.pgid)
			if tc.uid != "" {
				t.Setenv("UID", tc.uid)
			}
			if tc.pid != "" {
				t.Setenv("PID", tc.pid)
			}

			const filePath = "/assets/Quiet Hour/pilot.mp3"
			changeOwnership(filePath)
			if strings.Join(keys, ",") != "PUID,PGID" {
				t.Fatalf("env reads = %v, want [PUID PGID]", keys)
			}

			if !tc.wantID {
				if len(rec.calls) != 0 {
					t.Fatalf("chown attempted with %+v", rec.calls)
				}
				return
			}
			if len(rec.calls) != 1 {
				t.Fatalf("calls = %+v", rec.calls)
			}
			assertChowned(t, rec.calls, filePath, atoiEnv(t, "PUID"), atoiEnv(t, "PGID"))
			if rec.calls[0].uid == 7 || rec.calls[0].gid == 8 {
				t.Fatalf("chown used UID/PID decoy: %+v", rec.calls[0])
			}
		})
	}
}

func atoiEnv(t *testing.T, key string) int {
	t.Helper()
	value, err := strconv.Atoi(os.Getenv(key))
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestChangeOwnershipLogsChownFailure(t *testing.T) {
	logs := capturePlexLogs(t)
	var rec chownRecorder
	rec.install(t, func(string, int, int) error {
		return errors.New("operation not permitted")
	})
	t.Setenv("PUID", "1000")
	t.Setenv("PGID", "100")

	const filePath = "/assets/Quiet Hour/pilot.mp3"
	changeOwnership(filePath)

	assertChowned(t, rec.calls, filePath, 1000, 100)
	text := joinedLogs(logs)
	if !strings.Contains(text, "Could not change ownership of "+filePath) || !strings.Contains(text, "operation not permitted") {
		t.Fatalf("logs = %s", text)
	}
}

func serveBytes(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDownloadOwnsNewEpisodeAndShowDirectory(t *testing.T) {
	setupServiceTest(t)
	t.Setenv("UID", "7")
	t.Setenv("PID", "8")
	t.Setenv("PUID", "1000")
	t.Setenv("PGID", "100")
	var rec chownRecorder
	rec.install(t, nil)

	const show = "Quiet Hour"
	const title = "Pilot"
	srv := serveBytes(t, "episode-bytes")
	link := srv.URL + "/episode.mp3"
	got, err := Download(link, title, show, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	dir := path.Join(os.Getenv("DATA"), showDirectoryName(show, ""))
	want := path.Join(dir, episodeFileName(title, "", "", ".mp3", nil))
	if got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "episode-bytes" {
		t.Fatalf("body = %q", data)
	}
	assertOwnerPair(t, rec.calls, 1000, 100)
	assertChowned(t, rec.calls, dir, 1000, 100)
	assertChowned(t, rec.calls, got, 1000, 100)
}

func TestDownloadSkipsChownWhenUnset(t *testing.T) {
	setupServiceTest(t)
	unsetEnv(t, "PUID")
	unsetEnv(t, "PGID")
	t.Setenv("UID", "7")
	t.Setenv("PID", "8")
	var rec chownRecorder
	rec.install(t, func(string, int, int) error {
		t.Fatal("chown was attempted")
		return nil
	})

	srv := serveBytes(t, "episode-bytes")
	got, err := Download(srv.URL+"/episode.mp3", "Pilot", "Quiet Hour", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "episode-bytes" {
		t.Fatalf("body = %q", data)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("chown attempted: %+v", rec.calls)
	}
}

func TestDownloadSucceedsWhenChownFails(t *testing.T) {
	setupServiceTest(t)
	logs := capturePlexLogs(t)
	t.Setenv("PUID", "1000")
	t.Setenv("PGID", "100")
	var rec chownRecorder
	rec.install(t, func(string, int, int) error {
		return errors.New("operation not permitted")
	})

	srv := serveBytes(t, "episode-bytes")
	got, err := Download(srv.URL+"/episode.mp3", "Pilot", "Quiet Hour", "", "", "")
	if err != nil {
		t.Fatalf("download returned %v", err)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "episode-bytes" {
		t.Fatalf("body = %q", data)
	}
	if len(rec.calls) == 0 {
		t.Fatal("chown was not attempted")
	}
	text := joinedLogs(logs)
	if !strings.Contains(text, "Could not change ownership") || !strings.Contains(text, "operation not permitted") {
		t.Fatalf("logs = %s", text)
	}
}

func TestCoverAndEpisodeImageAreChowned(t *testing.T) {
	setupServiceTest(t)
	t.Setenv("PUID", "1000")
	t.Setenv("PGID", "100")
	var rec chownRecorder
	rec.install(t, nil)

	const show = "Quiet Hour"
	srv := serveBytes(t, "jpeg-bytes")
	coverLink := srv.URL + "/cover.jpg"
	cover, err := DownloadPodcastCoverImage(coverLink, show, "")
	if err != nil {
		t.Fatal(err)
	}
	dir := path.Join(os.Getenv("DATA"), showDirectoryName(show, ""))
	if cover != path.Join(dir, getFileName(coverLink, "folder", "", ".jpg")) {
		t.Fatalf("cover path = %q", cover)
	}
	imageLink := srv.URL + "/image.jpg"
	image, err := DownloadImage(imageLink, "episode-1", show, "")
	if err != nil {
		t.Fatal(err)
	}
	if image != path.Join(dir, "images", getFileName(imageLink, "episode-1", "episode-1", ".jpg")) {
		t.Fatalf("image path = %q", image)
	}
	assertOwnerPair(t, rec.calls, 1000, 100)
	assertChowned(t, rec.calls, dir, 1000, 100)
	assertChowned(t, rec.calls, cover, 1000, 100)
	assertChowned(t, rec.calls, path.Join(dir, "images"), 1000, 100)
	assertChowned(t, rec.calls, image, 1000, 100)
}

func TestAlbumNfoAndBackupAreChowned(t *testing.T) {
	setupServiceTest(t)
	t.Setenv("PUID", "1000")
	t.Setenv("PGID", "100")
	var rec chownRecorder
	rec.install(t, nil)

	podcast := &db.Podcast{
		Base:  db.Base{ID: "show-1"},
		Title: "Quiet Hour",
		Image: "http://example.test/cover.jpg",
	}
	if err := CreateNfoFile(podcast); err != nil {
		t.Fatal(err)
	}
	dir := path.Join(os.Getenv("DATA"), showDirectoryName(podcast.Title, podcast.ID))
	nfo := path.Join(dir, "album.nfo")
	body, err := os.ReadFile(nfo)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), podcast.Title) {
		t.Fatalf("nfo = %s", body)
	}

	name, err := CreateBackup()
	if err != nil {
		t.Fatal(err)
	}
	archive := path.Join(os.Getenv("CONFIG"), "backups", name)
	if _, err := os.Stat(archive); err != nil {
		t.Fatal(err)
	}

	assertOwnerPair(t, rec.calls, 1000, 100)
	assertChowned(t, rec.calls, dir, 1000, 100)
	assertChowned(t, rec.calls, nfo, 1000, 100)
	assertChowned(t, rec.calls, path.Join(os.Getenv("CONFIG"), "backups"), 1000, 100)
	assertChowned(t, rec.calls, archive, 1000, 100)
}
