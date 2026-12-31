package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOPML(t *testing.T) {
	dir := t.TempDir()
	open := func(name string) *library {
		lib, err := openLibrary(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return lib
	}
	lib := open("data.json")
	lib.Subscriptions = []channel{
		{ID: "UCsBjURrPoezykLs9EqgamOA", Name: `<"Fire" & ship>`, Tags: []string{"dev", "short videos"}},
		{ID: "UCdBK94H6oZT2Q7l0-b0xmMg", Name: "Über"},
	}
	path := filepath.Join(dir, "subscriptions.opml")
	if err := exportOPML(io.Discard, lib, path); err != nil {
		t.Fatal(err)
	}
	again := open("again.json")
	for range 2 {
		if err := importFiles(io.Discard, again, []string{path}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(again.Subscriptions, lib.Subscriptions) {
			t.Errorf("got %+v, want %+v", again.Subscriptions, lib.Subscriptions)
		}
	}

	var out bytes.Buffer
	if err := exportOPML(&out, lib, "-"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); !bytes.Equal(data, out.Bytes()) {
		t.Errorf("the file has %s, %v, want %s", data, err, out.String())
	}
}

// From other programs, with groups, other feeds and only some attributes.
func TestReadOPML(t *testing.T) {
	const list = `<opml version="1.1"><body>
		<outline text="News"><outline text="Blog" type="rss" xmlUrl="https://go.dev/blog/feed.atom"/>
			<outline text="Fireship" type="rss" xmlUrl="https://www.youtube.com/feeds/videos.xml?channel_id=UCsBjURrPoezykLs9EqgamOA"/></outline>
		<outline title="Go" xmlUrl="http://youtube.com/feeds/videos.xml?channel_id=UCdBK94H6oZT2Q7l0-b0xmMg"/>
	</body></opml>`
	var d importData
	if found, err := d.read([]byte(list)); err != nil || !found {
		t.Fatalf("got %v, %v", found, err)
	}
	if len(d.subscriptions) != 2 || d.subscriptions[0].Name != "Fireship" || d.subscriptions[1].Name != "Go" || len(d.subscriptions[0].Tags) != 0 {
		t.Errorf("subscriptions = %+v", d.subscriptions)
	}
}
