package tags

func pictureMIME(picture []byte) (string, bool) {
	switch {
	case isJPEG(picture):
		return "image/jpeg", true
	case isPNG(picture):
		return "image/png", true
	default:
		return "", false
	}
}

func pictureMP4Type(picture []byte) (uint32, bool) {
	switch {
	case isJPEG(picture):
		return dataJPEG, true
	case isPNG(picture):
		return dataPNG, true
	default:
		return 0, false
	}
}

func isJPEG(picture []byte) bool {
	return len(picture) >= 3 && picture[0] == 0xff && picture[1] == 0xd8 && picture[2] == 0xff
}

func isPNG(picture []byte) bool {
	return len(picture) >= 8 &&
		picture[0] == 0x89 && picture[1] == 'P' && picture[2] == 'N' && picture[3] == 'G' &&
		picture[4] == 0x0d && picture[5] == 0x0a && picture[6] == 0x1a && picture[7] == 0x0a
}
