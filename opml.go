package main

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
)

// opml is a list of feeds, as feed readers and other YouTube clients use it.
type opml struct {
	XMLName  xml.Name  `xml:"opml"`
	Version  string    `xml:"version,attr"`
	Title    string    `xml:"head>title"`
	Outlines []outline `xml:"body>outline"`
}

// outline is a feed or a group of them.
type outline struct {
	Text     string    `xml:"text,attr"`
	Title    string    `xml:"title,attr"`
	Type     string    `xml:"type,attr,omitempty"`
	FeedURL  string    `xml:"xmlUrl,attr,omitempty"`
	PageURL  string    `xml:"htmlUrl,attr,omitempty"`
	Category string    `xml:"category,attr,omitempty"` // the tags, separated by commas
	Outlines []outline `xml:"outline"`
}

func formatOPML(channels []channel) ([]byte, error) {
	const title = "YouTube Subscriptions"
	group := outline{Text: title, Title: title}
	for _, ch := range channels {
		group.Outlines = append(group.Outlines, outline{
			Text: ch.Name, Title: ch.Name, Type: "rss",
			FeedURL:  youtubeURL + "/feeds/videos.xml?channel_id=" + ch.ID,
			PageURL:  youtubeURL + "/channel/" + ch.ID,
			Category: strings.Join(ch.Tags, ","),
		})
	}
	data, err := xml.MarshalIndent(opml{Version: "2.0", Title: title, Outlines: []outline{group}}, "", "  ")
	return append([]byte(xml.Header), append(data, '\n')...), err
}

// readOPML adds the YouTube channels among the feeds. It returns false if there
// are none.
func (d *importData) readOPML(data []byte) (bool, error) {
	var list opml
	if err := xml.Unmarshal(data, &list); err != nil {
		return false, err
	}
	return d.addOutlines(list.Outlines), nil
}

func (d *importData) addOutlines(outlines []outline) bool {
	found := false
	for _, o := range outlines {
		if u, err := url.Parse(o.FeedURL); err == nil && strings.TrimPrefix(u.Hostname(), "www.") == "youtube.com" {
			if id := u.Query().Get("channel_id"); channelID.MatchString(id) {
				var tags []string
				for _, tag := range strings.Split(o.Category, ",") {
					tags = append(tags, strings.TrimSpace(tag))
				}
				name := o.Title
				if name == "" {
					name = o.Text
				}
				d.addSubscription(id, name, tags...)
				found = true
			}
		}
		if d.addOutlines(o.Outlines) {
			found = true
		}
	}
	return found
}

// exportOPML writes the subscriptions to the file at path, or to w if path is "-".
func exportOPML(w io.Writer, lib *library, path string) error {
	data, err := formatOPML(lib.Subscriptions)
	if err != nil {
		return err
	}
	if path == "-" {
		_, err := w.Write(data)
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(w, "Exported %d subscriptions to %s\n", len(lib.Subscriptions), path)
	return nil
}
