// Package tags writes the episode metadata Plex uses to keep a show as one album.
package tags

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Episode is the tag set written onto one audio file.
// Date is a full date, YYYY-MM-DD. An empty Date leaves the date tag unchanged,
// unless ClearDate is set, which removes the date and year tags.
// Track is the number Plex sorts by, smallest first. Zero leaves the track tag unchanged.
// Picture is a JPEG or PNG front cover. A nil Picture leaves embedded art unchanged,
// unless ClearPicture is set, which removes it.
// The compilation flag is always removed so Plex does not file the show under Various Artists.
type Episode struct {
	Title        string
	Album        string
	AlbumArtist  string
	Artist       string
	Date         string
	Track        int
	Genre        string
	Picture      []byte
	ClearDate    bool
	ClearPicture bool
}

// Write replaces the episode tags in path.
// .mp3 is written as ID3v2.4. .m4a and .mp4 are written as MP4 atoms.
// Any other extension is left unchanged: the path is logged once and Write returns nil.
// The original file is replaced only after the new bytes are complete.
func Write(path string, episode Episode) error {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return rewrite(path, func(tmp string) error {
			return writeMP3(tmp, episode)
		})
	case ".m4a", ".mp4":
		return rewrite(path, func(tmp string) error {
			return writeMP4(tmp, episode)
		})
	default:
		log.Printf("episode tags: leaving %s unchanged", path)
		return nil
	}
}

// rewrite applies mutate to a copy, then replaces path.
// A failure deletes the copy and leaves path as it was.
func rewrite(path string, mutate func(tmp string) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".podgrab-tag-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	done := false
	defer func() {
		if !done {
			os.Remove(tmpName)
		}
	}()

	if err := copyFile(tmpName, path); err != nil {
		return err
	}
	if err := mutate(tmpName); err != nil {
		return fmt.Errorf("tag %s: %w", path, err)
	}
	// Match a finished download. A media scanner running as another user cannot read 0600.
	if err := os.Chmod(tmpName, 0644); err != nil {
		return err
	}
	// The temp file is owned by this process. Put the original owner back
	// before the rename, so a PUID/PGID download is not replaced by root.
	if err := preserveOwner(tmpName, path); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	done = true
	return nil
}

func preserveOwner(dst, src string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if err := os.Chown(dst, int(stat.Uid), int(stat.Gid)); err != nil {
		return fmt.Errorf("keep owner of %s: %w", src, err)
	}
	return nil
}

func copyFile(dst, src string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
