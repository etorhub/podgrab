package service

import (
	"os"
	"path"
	"strings"
	"testing"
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
