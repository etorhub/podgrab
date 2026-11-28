package service

import (
	"testing"

	"github.com/akhilrex/podgrab/model"
)

func TestUnmarshalXMLAcceptsISO88591(t *testing.T) {
	// Café español: niño — bytes that differ from UTF-8 (é=E9, ñ=F1).
	body := []byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n" +
		"<rss version=\"2.0\"><channel><title>Caf\xe9 espa\xf1ol: ni\xf1o</title>" +
		"<description>Descripci\xf3n</description></channel></rss>")

	var response model.PodcastData
	if err := unmarshalXML(body, &response); err != nil {
		t.Fatal(err)
	}
	if response.Channel.Title != "Café español: niño" {
		t.Fatalf("title = %q", response.Channel.Title)
	}
	if response.Channel.Description != "Descripción" {
		t.Fatalf("description = %q", response.Channel.Description)
	}
}

func TestUnmarshalXMLAcceptsWindows1252(t *testing.T) {
	// Euro sign is 0x80 in windows-1252 and is not a valid ISO-8859-1 character.
	body := []byte("<?xml version=\"1.0\" encoding=\"windows-1252\"?>\n" +
		"<rss version=\"2.0\"><channel><title>Precio: 5\x80</title></channel></rss>")

	var response model.PodcastData
	if err := unmarshalXML(body, &response); err != nil {
		t.Fatal(err)
	}
	if response.Channel.Title != "Precio: 5€" {
		t.Fatalf("title = %q", response.Channel.Title)
	}
}

func TestUnmarshalXMLStillAcceptsUTF8(t *testing.T) {
	body := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Café español</title></channel></rss>`)

	var response model.PodcastData
	if err := unmarshalXML(body, &response); err != nil {
		t.Fatal(err)
	}
	if response.Channel.Title != "Café español" {
		t.Fatalf("title = %q", response.Channel.Title)
	}
}

func TestParseOpmlAcceptsISO88591(t *testing.T) {
	content := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n" +
		"<opml version=\"2.0\"><body><outline text=\"Ni\xf1os\" xmlUrl=\"https://example.com/feed.xml\"/></body></opml>"

	parsed, err := ParseOpml(content)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Body.Outline) != 1 {
		t.Fatalf("outlines = %d", len(parsed.Body.Outline))
	}
	if parsed.Body.Outline[0].AttrText != "Niños" {
		t.Fatalf("text = %q", parsed.Body.Outline[0].AttrText)
	}
}
