package service

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/etorhub/podgrab/internal/sanitize"
	stringy "github.com/gobeam/stringy"
)

const (
	fallbackShowName    = "podcast"
	fallbackEpisodeName = "episode"
	maxComponentBytes   = 255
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
		// '.' joins the previous sanitize.Name set [./]. "Dr. Who" is already
		// stored as "Dr- Who", so leaving the dot would open a second folder.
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
		name = fallbackShowName
	}
	return truncateRunes(name, maxComponentBytes)
}

// showIDSuffix is the stable discriminator appended when two shows would
// otherwise share a directory. It is the first eight characters of the podcast id.
func showIDSuffix(podcastID string) string {
	if podcastID == "" {
		return ""
	}
	suffix := podcastID
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	suffix = sanitizeComponent(suffix)
	if !usableComponent(suffix) {
		return ""
	}
	return suffix
}

// suffixedShowDirectory is plain plus the podcast id suffix, still one component.
func suffixedShowDirectory(plain, podcastID string) string {
	suffix := showIDSuffix(podcastID)
	if suffix == "" || plain == "" {
		return plain
	}
	tail := "-" + suffix
	if len(plain)+len(tail) <= maxComponentBytes {
		return plain + tail
	}
	head := truncateRunes(plain, maxComponentBytes-len(tail))
	if head == "" {
		return truncateRunes(suffix, maxComponentBytes)
	}
	return head + tail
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

func linkExtension(link, defaultExtension string) string {
	fileURL, err := url.Parse(link)
	if err != nil {
		return defaultExtension
	}
	return extensionOf(fileURL.Path, defaultExtension)
}

func extensionOf(urlPath, defaultExtension string) string {
	ext := filepath.Ext(urlPath)
	if ext == "" {
		return defaultExtension
	}
	return ext
}

func getFileName(link, title, itemID, defaultExtension string) string {
	return episodeStem(title, itemID) + linkExtension(link, defaultExtension)
}

// truncateRunes cuts s to at most maxBytes without splitting a rune.
func truncateRunes(s string, maxBytes int) string {
	if maxBytes <= 0 || s == "" {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	size := 0
	for i, r := range s {
		n := utf8.RuneLen(r)
		if size+n > maxBytes {
			return s[:i]
		}
		size += n
	}
	return s
}

func prefixPart(prefix string) string {
	if prefix == "" {
		return ""
	}
	return prefix + "-"
}

// plainEpisodeFileName is the episode file name before a collision suffix.
// The prefix and extension are reserved so the component stays within 255 bytes.
func plainEpisodeFileName(title, itemID, prefix, ext string) string {
	stem := episodeStem(title, itemID)
	return fitEpisodeComponent(prefixPart(prefix), stem, ext, maxComponentBytes)
}

func fitEpisodeComponent(prefixPart, stem, ext string, max int) string {
	budget := max - len(prefixPart) - len(ext)
	if budget < 1 {
		return truncateRunes(prefixPart+stem+ext, max)
	}
	if len(stem) > budget {
		stem = truncateRunes(stem, budget)
	}
	return prefixPart + stem + ext
}

// episodeFileName appends a short hash when another episode in the show has the
// same plain name. A plain name that is unique and fits is returned unchanged,
// including when that file is already on disk, so the episode is not downloaded again.
func episodeFileName(title, itemID, prefix, ext string, siblingPlain []string) string {
	plain := plainEpisodeFileName(title, itemID, prefix, ext)
	if len(plain) <= maxComponentBytes && !containsString(siblingPlain, plain) {
		return plain
	}
	return suffixedEpisodeFileName(title, itemID, prefix, ext)
}

func episodeNameSuffix(title, itemID string) string {
	// The item id is mixed in so two episodes with the same title do not share a file.
	sum := sha256.Sum256([]byte(title + "\x00" + itemID))
	return hex.EncodeToString(sum[:])[:8]
}

func suffixedEpisodeFileName(title, itemID, prefix, ext string) string {
	suffix := episodeNameSuffix(title, itemID)
	tail := "-" + suffix + ext
	if len(tail) > maxComponentBytes {
		return truncateRunes(suffix+ext, maxComponentBytes)
	}
	body := truncateRunes(prefixPart(prefix)+episodeStem(title, itemID), maxComponentBytes-len(tail))
	return body + tail
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
