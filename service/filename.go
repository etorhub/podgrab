package service

import (
	"net/url"
	"path/filepath"
	"strings"

	"github.com/akhilrex/podgrab/internal/sanitize"
	stringy "github.com/gobeam/stringy"
)

const (
	fallbackShowName    = "podcast"
	fallbackEpisodeName = "episode"
)

// sanitizeComponent makes one file or directory name safe on Linux and Windows.
// It does not treat the title as a path: slashes stay in the name as dashes
// instead of being cut away by path.Base or path.Clean.
func sanitizeComponent(name string) string {
	name = strings.Trim(name, " ")
	if name == "" || name == "." || name == ".." {
		return ""
	}
	name = replaceUnsafeFileRunes(name)
	name = strings.Trim(name, " ")
	name = sanitize.Accents(name)
	name = collapseDashes(name)
	name = strings.TrimRight(name, ". ")
	name = strings.Trim(name, " ")
	if name == "." || name == ".." {
		return ""
	}
	return name
}

func replaceUnsafeFileRunes(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if unsafeFileRune(r) {
			b.WriteByte('-')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func unsafeFileRune(r rune) bool {
	if r < 0x20 || r == 0x7f {
		return true
	}
	switch r {
	case '<', '>', ':', '"', '/', '\\', '|', '?', '*',
		'.', '!', '&', '_', '=', '#', '+':
		return true
	default:
		return false
	}
}

func collapseDashes(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	prevDash := false
	for _, r := range name {
		if r == '-' {
			if prevDash {
				continue
			}
			prevDash = true
		} else {
			prevDash = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

func usableComponent(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

func cleanFileName(original string) string {
	return sanitizeComponent(original)
}

// showDirectoryName is the single path component for a show folder.
// An empty, ".", or ".." result uses the podcast id.
func showDirectoryName(title, podcastID string) string {
	name := sanitizeComponent(title)
	if !usableComponent(name) {
		name = sanitizeComponent(podcastID)
	}
	if !usableComponent(name) {
		return fallbackShowName
	}
	return name
}

// episodeStem is the kebab-cased file stem. Show directories are not kebab-cased.
// A stem that sanitizes away uses the podcast item id.
func episodeStem(title, itemID string) string {
	stem := kebabCase(sanitizeComponent(title))
	if !usableComponent(stem) {
		stem = kebabCase(sanitizeComponent(itemID))
	}
	if !usableComponent(stem) {
		return fallbackEpisodeName
	}
	return stem
}

func kebabCase(name string) string {
	if name == "" {
		return ""
	}
	// KebabCase().Get() returns the original string when every character was a
	// separator, because an empty result falls back to the input.
	got := stringy.New(name).KebabCase().Get()
	if strings.Trim(got, "-") == "" {
		return ""
	}
	return got
}

func fileExtension(link, defaultExtension string) string {
	fileURL, err := url.Parse(link)
	checkError(err)
	ext := filepath.Ext(fileURL.Path)
	if ext == "" {
		return defaultExtension
	}
	return ext
}

func getFileName(link, title, itemID, defaultExtension string) string {
	return episodeStem(title, itemID) + fileExtension(link, defaultExtension)
}
