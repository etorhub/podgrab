package tags

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"os"

	"github.com/Eyevinn/mp4ff/mp4"
)

const (
	atomTitle       = "\xa9nam"
	atomAlbum       = "\xa9alb"
	atomAlbumArtist = "aART"
	atomArtist      = "\xa9ART"
	atomDay         = "\xa9day"
	atomTrack       = "trkn"
	atomGenre       = "\xa9gen"
	atomCover       = "covr"

	dataUTF8     = 1
	dataJPEG     = 13
	dataPNG      = 14
	dataImplicit = 0
)

func writeMP4(path string, episode Episode) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	parsed, err := mp4.DecodeFile(in)
	in.Close()
	if err != nil {
		return err
	}
	if parsed.IsFragmented() {
		return fmt.Errorf("fragmented mp4")
	}
	if parsed.Moov == nil {
		return fmt.Errorf("mp4 has no moov")
	}

	oldMdat := map[mp4.Box]uint64{}
	var pos uint64
	for _, child := range parsed.Children {
		if child.Type() == "mdat" {
			oldMdat[child] = pos
		}
		pos += child.Size()
	}
	// Decode records the on-disk mdat offset. Prefer it when the box tree was packed from zero.
	if parsed.Mdat != nil {
		if _, ok := oldMdat[parsed.Mdat]; ok {
			oldMdat[parsed.Mdat] = parsed.Mdat.StartPos
		}
	}

	if err := applyMP4Tags(parsed.Moov, episode, path); err != nil {
		return err
	}
	if err := shiftChunkOffsets(parsed, oldMdat); err != nil {
		return err
	}

	out, err := os.Create(path)
	if err != nil {
		return err
	}
	err = parsed.Encode(out)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func applyMP4Tags(moov *mp4.MoovBox, episode Episode, path string) error {
	ilst, err := ensureIlst(moov)
	if err != nil {
		return err
	}
	text := []struct {
		name  string
		value string
	}{
		{atomTitle, episode.Title},
		{atomAlbum, episode.Album},
		{atomAlbumArtist, episode.AlbumArtist},
		{atomArtist, episode.Artist},
		{atomGenre, episode.Genre},
	}
	for _, item := range text {
		box, err := itunesItem(item.name, dataUTF8, []byte(item.value))
		if err != nil {
			return err
		}
		replaceItem(ilst, box)
	}
	// cpil is the iTunes compilation flag. Plex files those albums under Various Artists.
	dropItem(ilst, "cpil")
	dropItem(ilst, "disk")
	if episode.ClearDate || episode.Date != "" {
		dropItem(ilst, atomDay)
	}
	if episode.Date != "" && !episode.ClearDate {
		box, err := itunesItem(atomDay, dataUTF8, []byte(episode.Date))
		if err != nil {
			return err
		}
		replaceItem(ilst, box)
	}
	if episode.Track > 0 {
		if episode.Track > 0xffff {
			return fmt.Errorf("track number %d exceeds 65535", episode.Track)
		}
		value := make([]byte, 8)
		binary.BigEndian.PutUint16(value[2:4], uint16(episode.Track))
		box, err := itunesItem(atomTrack, dataImplicit, value)
		if err != nil {
			return err
		}
		replaceItem(ilst, box)
	}
	if _, ok := pictureMP4Type(episode.Picture); episode.ClearPicture || ok {
		dropItem(ilst, atomCover)
	}
	if kind, ok := pictureMP4Type(episode.Picture); ok {
		box, err := itunesItem(atomCover, kind, episode.Picture)
		if err != nil {
			return err
		}
		replaceItem(ilst, box)
	} else if len(episode.Picture) > 0 {
		log.Printf("episode tags: skipping cover in %s", path)
	}
	return nil
}

func ensureIlst(moov *mp4.MoovBox) (*mp4.IlstBox, error) {
	var udta *mp4.UdtaBox
	for _, child := range moov.Children {
		if box, ok := child.(*mp4.UdtaBox); ok {
			udta = box
			break
		}
	}
	if udta == nil {
		udta = &mp4.UdtaBox{}
		moov.AddChild(udta)
	}

	var meta *mp4.MetaBox
	for _, child := range udta.Children {
		if box, ok := child.(*mp4.MetaBox); ok {
			meta = box
			break
		}
	}
	if meta == nil {
		hdlr, err := mp4.CreateHdlr("mdir")
		if err != nil {
			return nil, err
		}
		meta = mp4.CreateMetaBox(0, hdlr)
		udta.AddChild(meta)
	}

	for _, child := range meta.Children {
		if ilst, ok := child.(*mp4.IlstBox); ok {
			return ilst, nil
		}
	}
	ilst := &mp4.IlstBox{}
	meta.AddChild(ilst)
	return ilst, nil
}

func replaceItem(ilst *mp4.IlstBox, item mp4.Box) {
	dropItem(ilst, item.Type())
	ilst.Children = append(ilst.Children, item)
}

func dropItem(ilst *mp4.IlstBox, name string) {
	next := make([]mp4.Box, 0, len(ilst.Children))
	for _, child := range ilst.Children {
		if child.Type() == name {
			continue
		}
		next = append(next, child)
	}
	ilst.Children = next
}

// itunesItem is one ilst entry: a four-character atom containing a data atom.
func itunesItem(name string, dataType uint32, value []byte) (*mp4.UnknownBox, error) {
	if len(name) != 4 {
		return nil, fmt.Errorf("mp4 atom name %q", name)
	}
	body := make([]byte, 8+len(value))
	binary.BigEndian.PutUint32(body[0:4], dataType)
	copy(body[8:], value)
	dataBox := mp4.CreateUnknownBox("data", uint64(8+len(body)), body)
	var raw bytes.Buffer
	if err := dataBox.Encode(&raw); err != nil {
		return nil, err
	}
	encoded := raw.Bytes()
	return mp4.CreateUnknownBox(name, uint64(8+len(encoded)), encoded), nil
}

// shiftChunkOffsets keeps sample data pointed at the mdat payload after moov changes size.
func shiftChunkOffsets(file *mp4.File, oldMdat map[mp4.Box]uint64) error {
	if file.Moov == nil {
		return fmt.Errorf("mp4 has no moov")
	}
	var pos uint64
	deltas := make(map[mp4.Box]int64, len(oldMdat))
	for _, child := range file.Children {
		if old, ok := oldMdat[child]; ok {
			deltas[child] = int64(pos) - int64(old)
		}
		pos += child.Size()
	}

	traks := file.Moov.Traks
	if len(traks) == 0 && file.Moov.Trak != nil {
		traks = []*mp4.TrakBox{file.Moov.Trak}
	}
	for _, trak := range traks {
		stbl, err := sampleTable(trak)
		if err != nil {
			return err
		}
		if stbl.Stco == nil && stbl.Co64 == nil {
			if err := requireNoShift(deltas); err != nil {
				return err
			}
			continue
		}
		if stbl.Stco != nil {
			for i, off := range stbl.Stco.ChunkOffset {
				delta, err := deltaFor(uint64(off), oldMdat, deltas)
				if err != nil {
					return err
				}
				next := int64(off) + delta
				if next < 0 || next > math.MaxUint32 {
					return fmt.Errorf("chunk offset %d exceeds 32 bits", next)
				}
				stbl.Stco.ChunkOffset[i] = uint32(next)
			}
		}
		if stbl.Co64 != nil {
			for i, off := range stbl.Co64.ChunkOffset {
				delta, err := deltaFor(off, oldMdat, deltas)
				if err != nil {
					return err
				}
				next := int64(off) + delta
				if next < 0 {
					return fmt.Errorf("chunk offset %d is negative", next)
				}
				stbl.Co64.ChunkOffset[i] = uint64(next)
			}
		}
	}
	return nil
}

func requireNoShift(deltas map[mp4.Box]int64) error {
	for _, delta := range deltas {
		if delta != 0 {
			return fmt.Errorf("mp4 track has no chunk offsets")
		}
	}
	return nil
}

func deltaFor(offset uint64, oldMdat map[mp4.Box]uint64, deltas map[mp4.Box]int64) (int64, error) {
	var matched bool
	var delta int64
	for box, old := range oldMdat {
		end := old + box.Size()
		if offset < old || offset >= end {
			continue
		}
		if matched && deltas[box] != delta {
			return 0, fmt.Errorf("chunk offset %d matches more than one mdat", offset)
		}
		matched = true
		delta = deltas[box]
	}
	if !matched {
		return 0, fmt.Errorf("chunk offset %d is outside mdat", offset)
	}
	return delta, nil
}

func sampleTable(trak *mp4.TrakBox) (*mp4.StblBox, error) {
	if trak == nil || trak.Mdia == nil || trak.Mdia.Minf == nil || trak.Mdia.Minf.Stbl == nil {
		return nil, fmt.Errorf("mp4 track is missing a sample table")
	}
	return trak.Mdia.Minf.Stbl, nil
}
