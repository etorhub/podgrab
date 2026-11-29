package tags_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/Eyevinn/mp4ff/mp4"
	"github.com/akhilrex/podgrab/internal/tags"
	"github.com/bogem/id3v2/v2"
)

func TestWriteMP3Tags(t *testing.T) {
	cover := tinyJPEG(t)
	path := filepath.Join(t.TempDir(), "episode.mp3")
	payload := []byte("audio-bytes")
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	seedMP3(t, path, "Various Artists", "1999", "keep me")

	episode := showEpisode("The episode", "2024-03-15", 2, cover)
	if err := tags.Write(path, episode); err != nil {
		t.Fatal(err)
	}

	assertMode(t, path)
	got := readMP3(t, path)
	assertEpisode(t, got, episode)
	if got.comment != "keep me" {
		t.Fatalf("comment = %q", got.comment)
	}
	if got.year != "" {
		t.Fatalf("TYER = %q", got.year)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte("ID3")) || !bytes.HasSuffix(data, payload) {
		t.Fatalf("mp3 payload was not kept")
	}

	other := filepath.Join(t.TempDir(), "other.MP3")
	if err := os.WriteFile(other, payload, 0644); err != nil {
		t.Fatal(err)
	}
	later := showEpisode("Later episode", "2024-04-01", 3, nil)
	if err := tags.Write(other, later); err != nil {
		t.Fatal(err)
	}
	second := readMP3(t, other)
	if second.album != episode.Album || second.albumArtist != episode.AlbumArtist || second.artist != episode.Artist {
		t.Fatalf("shows differ: %+v vs %+v", second, got)
	}
	if second.date != "2024-04-01" || second.title != "Later episode" {
		t.Fatalf("second episode = %+v", second)
	}
	if second.picture != nil {
		t.Fatalf("picture = %d bytes", len(second.picture))
	}

	episode.Track = 9
	if err := tags.Write(path, episode); err != nil {
		t.Fatal(err)
	}
	assertSingleTextFrame(t, path, "TRCK", "9")
	assertSingleTextFrame(t, path, "TPE2", episode.AlbumArtist)
}

func TestWriteKeepsFileOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("chown requires root")
	}
	path := filepath.Join(t.TempDir(), "episode.mp3")
	if err := os.WriteFile(path, []byte("audio-bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	const uid, gid = 65534, 65534
	if err := os.Chown(path, uid, gid); err != nil {
		t.Fatal(err)
	}
	if err := tags.Write(path, showEpisode("Title", "2024-03-15", 1, nil)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Uid != uid || stat.Gid != gid {
		t.Fatalf("owner = %d:%d", stat.Uid, stat.Gid)
	}
}

func TestWriteMP3SkipsEmptyDateAndTrack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "episode.mp3")
	if err := os.WriteFile(path, []byte("audio-bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	episode := showEpisode("Title", "", 0, nil)
	if err := tags.Write(path, episode); err != nil {
		t.Fatal(err)
	}
	got := readMP3(t, path)
	if got.date != "" || got.track != "" {
		t.Fatalf("date = %q track = %q", got.date, got.track)
	}
	if got.album != "The Show" {
		t.Fatalf("album = %q", got.album)
	}
}

func TestWriteMP4Tags(t *testing.T) {
	cover := tinyJPEG(t)
	dir := t.TempDir()
	payload := []byte("m4a-payload-bytes")
	path := filepath.Join(dir, "episode.m4a")
	if err := os.WriteFile(path, minimalM4A(t, payload), 0600); err != nil {
		t.Fatal(err)
	}

	episode := showEpisode("The episode", "2024-03-15", 2, cover)
	if err := tags.Write(path, episode); err != nil {
		t.Fatal(err)
	}
	assertMode(t, path)
	got := readMP4(t, path)
	assertEpisode(t, got, episode)
	if got.comment != "keep me" {
		t.Fatalf("comment = %q", got.comment)
	}
	assertPayload(t, path, payload)

	// A second write replaces text tags. A missing picture leaves the cover already in the file.
	episode.Picture = nil
	if err := tags.Write(path, episode); err != nil {
		t.Fatal(err)
	}
	again := readMP4(t, path)
	if again.artist != "The Show" || !bytes.Equal(again.picture, cover) {
		t.Fatalf("artist = %q picture = %d bytes", again.artist, len(again.picture))
	}
	if again.comment != "keep me" {
		t.Fatalf("comment = %q", again.comment)
	}
	assertPayload(t, path, payload)

	other := filepath.Join(dir, "later.mp4")
	if err := os.WriteFile(other, minimalM4A(t, payload), 0644); err != nil {
		t.Fatal(err)
	}
	later := showEpisode("Later episode", "2024-04-01", 4, nil)
	if err := tags.Write(other, later); err != nil {
		t.Fatal(err)
	}
	second := readMP4(t, other)
	if second.album != "The Show" || second.albumArtist != "The Show" || second.artist != "The Show" {
		t.Fatalf("second = %+v", second)
	}
	if second.date != "2024-04-01" || second.title != "Later episode" || second.track != "4" {
		t.Fatalf("second = %+v", second)
	}
	assertPayload(t, other, payload)
}

func TestWriteLeavesOtherExtensions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "episode.ogg")
	body := []byte("ogg-bytes")
	if err := os.WriteFile(path, body, 0644); err != nil {
		t.Fatal(err)
	}
	if err := tags.Write(path, showEpisode("Title", "2024-03-15", 1, nil)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("body = %q", got)
	}
}

func TestWriteMP4FailureKeepsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "episode.m4a")
	body := []byte("not-an-mp4")
	if err := os.WriteFile(path, body, 0644); err != nil {
		t.Fatal(err)
	}
	err := tags.Write(path, showEpisode("Title", "2024-03-15", 1, nil))
	if err == nil {
		t.Fatal("expected tag error")
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("body = %q", got)
	}
}

type readTag struct {
	title       string
	album       string
	albumArtist string
	artist      string
	date        string
	track       string
	genre       string
	picture     []byte
	comment     string
	year        string
}

func TestWriteClearsCompilationYearAndPicture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "episode.mp3")
	if err := os.WriteFile(path, []byte("audio-bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	cover := tinyJPEG(t)
	tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatal(err)
	}
	tag.SetVersion(3)
	tag.SetYear("1999")
	tag.AddTextFrame("TCMP", tag.DefaultEncoding(), "1")
	tag.AddAttachedPicture(id3v2.PictureFrame{
		Encoding:    id3v2.EncodingUTF8,
		MimeType:    "image/jpeg",
		PictureType: id3v2.PTFrontCover,
		Picture:     cover,
	})
	if err := tag.Save(); err != nil {
		t.Fatal(err)
	}
	tag.Close()

	episode := showEpisode("Title", "", 1, nil)
	episode.ClearDate = true
	episode.ClearPicture = true
	if err := tags.Write(path, episode); err != nil {
		t.Fatal(err)
	}
	got := readMP3(t, path)
	if got.date != "" || got.year != "" || len(got.picture) != 0 {
		t.Fatalf("date=%q year=%q picture=%d", got.date, got.year, len(got.picture))
	}
	if got.album != "The Show" || got.artist != "The Show" || got.title != "Title" {
		t.Fatalf("identity = %+v", got)
	}
	opened, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	if frames := opened.GetFrames("TCMP"); len(frames) != 0 {
		t.Fatalf("compilation frames = %d", len(frames))
	}
}

func showEpisode(title, date string, track int, picture []byte) tags.Episode {
	return tags.Episode{
		Title:       title,
		Album:       "The Show",
		AlbumArtist: "The Show",
		Artist:      "The Show",
		Date:        date,
		Track:       track,
		Genre:       "Podcast",
		Picture:     picture,
	}
}

func assertEpisode(t *testing.T, got readTag, episode tags.Episode) {
	t.Helper()
	if got.title != episode.Title || got.album != episode.Album || got.albumArtist != episode.AlbumArtist || got.artist != episode.Artist {
		t.Fatalf("identity = %+v", got)
	}
	if got.album != "The Show" || got.date == got.album {
		t.Fatalf("album %q date %q", got.album, got.date)
	}
	if got.date != episode.Date {
		t.Fatalf("date = %q", got.date)
	}
	if episode.Track > 0 && got.track != strconv.Itoa(episode.Track) {
		t.Fatalf("track = %q", got.track)
	}
	if got.genre != "Podcast" {
		t.Fatalf("genre = %q", got.genre)
	}
	if episode.Picture != nil && !bytes.Equal(got.picture, episode.Picture) {
		t.Fatalf("picture = %d bytes, want %d", len(got.picture), len(episode.Picture))
	}
}

func assertMode(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0644 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
}

func seedMP3(t *testing.T, path, artist, year, comment string) {
	t.Helper()
	tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tag.Close()
	tag.SetVersion(3)
	tag.SetArtist(artist)
	tag.SetYear(year)
	tag.AddCommentFrame(id3v2.CommentFrame{
		Encoding:    id3v2.EncodingUTF8,
		Language:    "eng",
		Description: "note",
		Text:        comment,
	})
	if err := tag.Save(); err != nil {
		t.Fatal(err)
	}
}

func readMP3(t *testing.T, path string) readTag {
	t.Helper()
	tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tag.Close()
	got := readTag{
		title:       tag.Title(),
		album:       tag.Album(),
		albumArtist: tag.GetTextFrame("TPE2").Text,
		artist:      tag.Artist(),
		date:        tag.GetTextFrame("TDRC").Text,
		track:       tag.GetTextFrame("TRCK").Text,
		genre:       tag.Genre(),
		year:        tag.GetTextFrame("TYER").Text,
	}
	if frames := tag.GetFrames("APIC"); len(frames) > 0 {
		got.picture = frames[0].(id3v2.PictureFrame).Picture
	}
	if frames := tag.GetFrames(tag.CommonID("Comments")); len(frames) > 0 {
		got.comment = frames[0].(id3v2.CommentFrame).Text
	}
	return got
}

func assertSingleTextFrame(t *testing.T, path, id, text string) {
	t.Helper()
	tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tag.Close()
	frames := tag.GetFrames(id)
	if len(frames) != 1 {
		t.Fatalf("%s frames = %d", id, len(frames))
	}
	got, ok := frames[0].(id3v2.TextFrame)
	if !ok || got.Text != text {
		t.Fatalf("%s = %#v", id, frames[0])
	}
}

func readMP4(t *testing.T, path string) readTag {
	t.Helper()
	items := mp4Values(t, path)
	got := readTag{
		title:       items[atomName],
		album:       items[atomAlbum],
		albumArtist: items[atomAlbumArtist],
		artist:      items[atomArtist],
		date:        items[atomDay],
		genre:       items[atomGenre],
		comment:     items[atomComment],
	}
	if raw, ok := itemBytes(t, path)[atomTrack]; ok {
		if len(raw) < 4 {
			t.Fatalf("trkn = %d bytes", len(raw))
		}
		got.track = strconv.Itoa(int(binary.BigEndian.Uint16(raw[2:4])))
	}
	if raw, ok := itemBytes(t, path)[atomCover]; ok {
		got.picture = raw
	}
	return got
}

func assertPayload(t *testing.T, path string, payload []byte) {
	t.Helper()
	parsed := decodeMP4(t, path)
	stco := parsed.Moov.Trak.Mdia.Minf.Stbl.Stco
	if stco == nil || len(stco.ChunkOffset) != 1 {
		t.Fatal("missing chunk offset")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	off := int(stco.ChunkOffset[0])
	end := off + len(payload)
	if off < 0 || end > len(data) || !bytes.Equal(data[off:end], payload) {
		t.Fatalf("payload at %d not preserved", off)
	}
}

func minimalM4A(t *testing.T, payload []byte) []byte {
	t.Helper()
	file := mp4.NewFile()
	file.AddChild(mp4.NewFtyp("M4A ", 0, []string{"M4A ", "mp42", "isom"}), 0)

	moov := mp4.NewMoovBox()
	moov.AddChild(mp4.CreateMvhd())
	trak := mp4.CreateEmptyTrak(1, 44100, "audio", "und")
	stbl := trak.Mdia.Minf.Stbl
	stbl.Stts.SampleCount = []uint32{1}
	stbl.Stts.SampleTimeDelta = []uint32{1024}
	stbl.Stsc.Entries = []mp4.StscEntry{{FirstChunk: 1, SamplesPerChunk: 1}}
	stbl.Stsc.SampleDescriptionID = []uint32{1}
	stbl.Stsz.SampleUniformSize = uint32(len(payload))
	stbl.Stsz.SampleNumber = 1
	stbl.Stco.ChunkOffset = []uint32{0}
	moov.AddChild(trak)

	hdlr, err := mp4.CreateHdlr("mdir")
	if err != nil {
		t.Fatal(err)
	}
	meta := mp4.CreateMetaBox(0, hdlr)
	ilst := &mp4.IlstBox{}
	ilst.AddChild(textAtom(t, "\xa9ART", "Various Artists"))
	ilst.AddChild(textAtom(t, "\xa9day", "1999"))
	ilst.AddChild(textAtom(t, "\xa9cmt", "keep me"))
	meta.AddChild(ilst)
	udta := &mp4.UdtaBox{}
	udta.AddChild(meta)
	moov.AddChild(udta)
	file.AddChild(moov, 0)

	mdat := &mp4.MdatBox{}
	mdat.SetData(payload)
	file.AddChild(mdat, 0)
	var pos uint64
	for _, child := range file.Children {
		if child == mdat {
			stbl.Stco.ChunkOffset[0] = uint32(pos + mdat.HeaderSize())
			break
		}
		pos += child.Size()
	}

	var buf bytes.Buffer
	if err := file.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func textAtom(t *testing.T, name, value string) mp4.Box {
	t.Helper()
	body := make([]byte, 8+len(value))
	binary.BigEndian.PutUint32(body[0:4], 1)
	copy(body[8:], value)
	data := mp4.CreateUnknownBox("data", uint64(8+len(body)), body)
	var raw bytes.Buffer
	if err := data.Encode(&raw); err != nil {
		t.Fatal(err)
	}
	encoded := raw.Bytes()
	return mp4.CreateUnknownBox(name, uint64(8+len(encoded)), encoded)
}

func decodeMP4(t *testing.T, path string) *mp4.File {
	t.Helper()
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	parsed, err := mp4.DecodeFile(in)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func mp4Values(t *testing.T, path string) map[string]string {
	t.Helper()
	raw := itemBytes(t, path)
	values := make(map[string]string, len(raw))
	for name, value := range raw {
		if name == atomTrack || name == atomCover {
			continue
		}
		values[name] = string(value)
	}
	return values
}

func itemBytes(t *testing.T, path string) map[string][]byte {
	t.Helper()
	parsed := decodeMP4(t, path)
	ilst := findIlst(t, parsed.Moov)
	items := map[string][]byte{}
	for _, child := range ilst.Children {
		value, ok := atomValue(child)
		if !ok {
			t.Fatalf("atom %q has no data", child.Type())
		}
		items[child.Type()] = value
	}
	return items
}

// atomValue reads an ilst value. mp4ff parses ©nam and ©ART as containers
// and every other atom, including the data box inside them, as raw bytes.
func atomValue(child mp4.Box) ([]byte, bool) {
	switch box := child.(type) {
	case *mp4.UnknownBox:
		payload := box.Payload()
		if len(payload) < 16 || string(payload[4:8]) != "data" {
			return nil, false
		}
		return append([]byte(nil), payload[16:]...), true
	case *mp4.GenericContainerBox:
		for _, inner := range box.Children {
			data, ok := inner.(*mp4.DataBox)
			if !ok {
				continue
			}
			return append([]byte(nil), data.Data...), true
		}
	}
	return nil, false
}

func findIlst(t *testing.T, moov *mp4.MoovBox) *mp4.IlstBox {
	t.Helper()
	for _, child := range moov.Children {
		udta, ok := child.(*mp4.UdtaBox)
		if !ok {
			continue
		}
		for _, inner := range udta.Children {
			meta, ok := inner.(*mp4.MetaBox)
			if !ok {
				continue
			}
			for _, item := range meta.Children {
				if ilst, ok := item.(*mp4.IlstBox); ok {
					return ilst
				}
			}
		}
	}
	t.Fatal("ilst not found")
	return nil
}

func tinyJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const (
	atomName        = "\xa9nam"
	atomAlbum       = "\xa9alb"
	atomAlbumArtist = "aART"
	atomArtist      = "\xa9ART"
	atomDay         = "\xa9day"
	atomTrack       = "trkn"
	atomGenre       = "\xa9gen"
	atomCover       = "covr"
	atomComment     = "\xa9cmt"
)
