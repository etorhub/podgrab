package tags

import (
	"log"
	"strconv"

	"github.com/bogem/id3v2/v2"
)

func writeMP3(path string, episode Episode) error {
	tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		return err
	}
	defer tag.Close()

	// v2.4 stores the publication date in one TDRC frame.
	tag.SetVersion(4)
	tag.SetTitle(episode.Title)
	tag.SetAlbum(episode.Album)
	tag.SetArtist(episode.Artist)
	tag.DeleteFrames("TPE2")
	tag.AddTextFrame("TPE2", tag.DefaultEncoding(), episode.AlbumArtist)
	tag.SetGenre(episode.Genre)
	// A compilation flag makes Plex list the album under Various Artists.
	tag.DeleteFrames("TCMP")
	tag.DeleteFrames("TPOS")
	if episode.ClearDate || episode.Date != "" {
		// A different year on each episode makes Plex open a separate album per episode.
		tag.DeleteFrames("TDRC")
		tag.DeleteFrames("TYER")
		tag.DeleteFrames("TDAT")
		tag.DeleteFrames("TIME")
	}
	if episode.Date != "" && !episode.ClearDate {
		tag.SetYear(episode.Date)
	}
	if episode.Track > 0 {
		tag.DeleteFrames("TRCK")
		tag.AddTextFrame("TRCK", tag.DefaultEncoding(), strconv.Itoa(episode.Track))
	}
	if _, ok := pictureMIME(episode.Picture); episode.ClearPicture || ok {
		tag.DeleteFrames(tag.CommonID("Attached picture"))
	}
	if mime, ok := pictureMIME(episode.Picture); ok {
		tag.AddAttachedPicture(id3v2.PictureFrame{
			Encoding:    id3v2.EncodingUTF8,
			MimeType:    mime,
			PictureType: id3v2.PTFrontCover,
			Description: "Cover",
			Picture:     episode.Picture,
		})
	} else if len(episode.Picture) > 0 {
		log.Printf("episode tags: skipping cover in %s", path)
	}
	return tag.Save()
}
