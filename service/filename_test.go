package service

import (
	"os"
	"path"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeKeepsSafeNames(t *testing.T) {
	if got := showDirectoryName("Hello World", "pod"); got != "Hello World" {
		t.Fatalf("directory = %q", got)
	}
	if got := episodeStem("Hello World", "item"); got != "Hello-World" {
		t.Fatalf("stem = %q", got)
	}
	if got := showDirectoryName("Night: Vale", "pod"); got != "Night- Vale" {
		t.Fatalf("directory = %q", got)
	}
	if got := showDirectoryName("Night- Vale", "pod"); got != "Night- Vale" {
		t.Fatalf("directory = %q", got)
	}
	if got := showDirectoryName("Dr. Who", "pod"); got != "Dr- Who" {
		t.Fatalf("directory = %q", got)
	}
	if got := episodeStem("Dr. Who", "item"); got != "Dr-Who" {
		t.Fatalf("stem = %q", got)
	}
	if got := episodeStem("Café Episode", "item"); got != "Cafe-Episode" {
		t.Fatalf("stem = %q", got)
	}
	if got := showDirectoryName("Hello_World", "pod"); got != "Hello-World" {
		t.Fatalf("directory = %q", got)
	}
}

func TestSlashInTitleStaysOneComponent(t *testing.T) {
	data := t.TempDir()
	t.Setenv("DATA", data)

	for _, title := range []string{"Part 1/2", `Part 1\2`, "foo/../../bar"} {
		dir := createDataFolderIfNotExists(title, "pod-id")
		name := path.Base(dir)
		if strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
			t.Fatalf("title %q directory %q", title, name)
		}
		if path.Dir(dir) != data {
			t.Fatalf("title %q escaped to %q", title, dir)
		}
	}

	entries, err := os.ReadDir(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("directories = %d, want 2", len(entries))
	}
	// path.Base would have kept only the last segment.
	if showDirectoryName("foo/../../bar", "pod-id") != "foo-bar" {
		t.Fatalf("directory = %q", showDirectoryName("foo/../../bar", "pod-id"))
	}
}

func TestPartTitlesGetDifferentFileNames(t *testing.T) {
	first := getFileName("https://example.com/a.mp3", "Part 1/2", "item-1", ".mp3")
	second := getFileName("https://example.com/b.mp3", "Part 2/2", "item-2", ".mp3")
	if first != "Part-1-2.mp3" || second != "Part-2-2.mp3" {
		t.Fatalf("names = %q %q", first, second)
	}
	if first == second {
		t.Fatal("titles collapsed to one file name")
	}
	for _, name := range []string{first, second} {
		if strings.ContainsAny(name, `/\`) {
			t.Fatalf("separator in %q", name)
		}
	}
}

func TestIllegalCharactersAreReplaced(t *testing.T) {
	for _, title := range []string{"A*B", "A:B", "A*B:C", "Quote\"Name", "A<B>C|D?E"} {
		dir := showDirectoryName(title, "pod")
		file := getFileName("https://example.com/a.mp3", title, "item", ".mp3")
		for _, name := range []string{dir, file} {
			if strings.ContainsAny(name, `<>:"/\|?*`) {
				t.Fatalf("title %q left illegal characters in %q", title, name)
			}
		}
	}
	if strings.ContainsAny(showDirectoryName("Hello\nWorld", "pod"), "\n\r") {
		t.Fatal("control character kept")
	}
}

func TestAsteriskTitleStaysInsideShowDirectory(t *testing.T) {
	data := t.TempDir()
	t.Setenv("DATA", data)
	dir := createDataFolderIfNotExists("A Fine Show", "pod-id")
	file := getFileName("https://example.com/a.mp3", "********", "item-42", ".mp3")
	if file != "item-42.mp3" {
		t.Fatalf("file = %q", file)
	}
	full := path.Join(dir, file)
	rel := strings.TrimPrefix(full, data+"/")
	if rel == full || strings.Contains(rel, "..") || strings.Count(rel, "/") != 1 {
		t.Fatalf("path = %q", full)
	}
}

func TestEmptyShowNameUsesPodcastID(t *testing.T) {
	for _, title := range []string{"", "   ", ".", ".."} {
		got := showDirectoryName(title, "pod-1")
		if got != "pod-1" {
			t.Fatalf("title %q directory = %q", title, got)
		}
	}
	if got := showDirectoryName("..", ""); got != fallbackShowName {
		t.Fatalf("directory = %q", got)
	}
	if got := episodeStem("********", ""); got != fallbackEpisodeName {
		t.Fatalf("stem = %q", got)
	}
	if got := episodeStem(".", "item-9"); got != "item-9" {
		t.Fatalf("stem = %q", got)
	}
}

func TestComponentStaysWithin255Bytes(t *testing.T) {
	longShow := strings.Repeat("日", 100)
	dir := showDirectoryName(longShow, "pod")
	if len(dir) > maxComponentBytes || !utf8.ValidString(dir) || dir == "" {
		t.Fatalf("directory len=%d valid=%v", len(dir), utf8.ValidString(dir))
	}

	title := strings.Repeat("a", 300)
	file := plainEpisodeFileName(title, "item", "", ".mp3")
	if len(file) > maxComponentBytes || !strings.HasSuffix(file, ".mp3") || !utf8.ValidString(file) {
		t.Fatalf("file = %q len=%d", file, len(file))
	}
	if strings.Contains(strings.TrimSuffix(file, ".mp3"), "-") {
		t.Fatalf("plain truncated name has a suffix: %q", file)
	}

	prefix := "2020-01-02"
	withPrefix := plainEpisodeFileName(title, "item", prefix, ".mp3")
	if len(withPrefix) > maxComponentBytes || !strings.HasPrefix(withPrefix, prefix+"-") || !strings.HasSuffix(withPrefix, ".mp3") {
		t.Fatalf("prefixed = %q len=%d", withPrefix, len(withPrefix))
	}
}

func TestSuffixedShowDirectoryFits(t *testing.T) {
	id := "abcdef01-1234-5678-9abc-def012345678"
	if got := suffixedShowDirectory("Quietly Yours", id); got != "Quietly Yours-abcdef01" {
		t.Fatalf("directory = %q", got)
	}

	long := strings.Repeat("日", 100)
	plain := showDirectoryName(long, "pod")
	got := suffixedShowDirectory(plain, id)
	if len(got) > maxComponentBytes || !utf8.ValidString(got) || !strings.HasSuffix(got, "-abcdef01") {
		t.Fatalf("directory = %q len=%d", got, len(got))
	}
}

func TestUniqueLongNameOmitsHash(t *testing.T) {
	title := strings.Repeat("b", 300)
	plain := plainEpisodeFileName(title, "item", "", ".mp3")
	got := episodeFileName(title, "item", "", ".mp3", nil)
	if got != plain {
		t.Fatalf("unique file on disk = %q, want %q", got, plain)
	}
}

func TestSharedPlainNamesGetStableSuffixes(t *testing.T) {
	base := strings.Repeat("a", 300)
	firstTitle := base + "one"
	secondTitle := base + "two"
	firstPlain := plainEpisodeFileName(firstTitle, "item-1", "", ".mp3")
	secondPlain := plainEpisodeFileName(secondTitle, "item-2", "", ".mp3")
	if firstPlain != secondPlain {
		t.Fatalf("truncation did not collide: %q vs %q", firstPlain, secondPlain)
	}

	first := episodeFileName(firstTitle, "item-1", "", ".mp3", []string{secondPlain})
	second := episodeFileName(secondTitle, "item-2", "", ".mp3", []string{firstPlain})
	if first == second || first == firstPlain || second == secondPlain {
		t.Fatalf("names = %q %q plain %q", first, second, firstPlain)
	}
	for _, name := range []string{first, second} {
		if len(name) > maxComponentBytes || !utf8.ValidString(name) || strings.ContainsAny(name, `/\`) {
			t.Fatalf("bad name %q len=%d", name, len(name))
		}
	}
	again := episodeFileName(firstTitle, "item-1", "", ".mp3", []string{secondPlain})
	if again != first {
		t.Fatalf("suffix changed: %q vs %q", again, first)
	}

	helloQ := episodeFileName("Hello?", "item-1", "", ".mp3", []string{plainEpisodeFileName("Hello!", "item-2", "", ".mp3")})
	helloE := episodeFileName("Hello!", "item-2", "", ".mp3", []string{plainEpisodeFileName("Hello?", "item-1", "", ".mp3")})
	if helloQ == helloE || helloQ == "Hello.mp3" || helloE == "Hello.mp3" {
		t.Fatalf("sanitized collision = %q %q", helloQ, helloE)
	}
}

func TestMalformedEpisodeURLUsesDefaultExtension(t *testing.T) {
	got := getFileName("://not a url", "Episode", "item", ".mp3")
	if got != "Episode.mp3" {
		t.Fatalf("name = %q", got)
	}
}

func TestDuplicateTitlesGetDifferentSuffixes(t *testing.T) {
	plain := plainEpisodeFileName("Hello", "item-1", "", ".mp3")
	other := plainEpisodeFileName("Hello", "item-2", "", ".mp3")
	if plain != other {
		t.Fatalf("same title did not share a plain name: %q vs %q", plain, other)
	}
	first := episodeFileName("Hello", "item-1", "", ".mp3", []string{other})
	second := episodeFileName("Hello", "item-2", "", ".mp3", []string{plain})
	if first == second || first == plain || second == plain {
		t.Fatalf("names = %q %q plain %q", first, second, plain)
	}
	if len(first) > maxComponentBytes || len(second) > maxComponentBytes {
		t.Fatalf("lens %d %d", len(first), len(second))
	}

	prefix := strings.Repeat("p", 250)
	longFirst := episodeFileName("Hello", "item-1", prefix, ".mp3", []string{plainEpisodeFileName("Hello", "item-2", prefix, ".mp3")})
	longSecond := episodeFileName("Hello", "item-2", prefix, ".mp3", []string{plainEpisodeFileName("Hello", "item-1", prefix, ".mp3")})
	if longFirst == longSecond || len(longFirst) > maxComponentBytes || len(longSecond) > maxComponentBytes {
		t.Fatalf("long prefix names = %q %q", longFirst, longSecond)
	}
	if !strings.HasSuffix(longFirst, ".mp3") || !strings.HasSuffix(longSecond, ".mp3") {
		t.Fatalf("extension dropped: %q %q", longFirst, longSecond)
	}
	if !utf8.ValidString(longFirst) || !utf8.ValidString(longSecond) {
		t.Fatal("invalid UTF-8")
	}
}
