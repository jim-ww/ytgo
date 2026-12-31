package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestDownloadArgs(t *testing.T) {
	videos := []video{testVideo(1), testVideo(2)}
	for _, tt := range []struct {
		cfg       config
		cookies   []string
		audioOnly bool
		want      []string
	}{
		{config{DownloadDir: "/d"}, nil, false, nil},
		{config{DownloadDir: "/d", MaxHeight: 720, VideoCacheMB: 1}, nil, false,
			[]string{"--format", "bestvideo[height<=?720]+bestaudio/best[height<=?720]/best"}},
		{config{DownloadDir: "/d", MaxHeight: 720}, []string{"--cookies", "/c"}, true,
			[]string{"--format", "bestaudio/best", "--extract-audio", "--cookies", "/c"}},
	} {
		got := downloadArgs(tt.cfg, tt.cookies, videos, tt.audioOnly)
		want := append(tt.want, "--", videos[0].url(), videos[1].url())
		const common = 8
		if !slices.Equal(got[common:], want) {
			t.Errorf("got %q, want %q at the end", got, want)
		}
		if i := slices.Index(got, "--paths"); i < 0 || got[i+1] != "/d" {
			t.Errorf("not saved to /d: %q", got)
		}
	}
}

func TestUIDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	dir := t.TempDir()
	// Saves all videos but the failing one, and leaves out number 3.
	script := `#!/bin/sh
status=0
for arg; do
	case $arg in
	*` + failingVideo + `) echo "ERROR: not available" >&2; status=1;;
	*00000000003) ;;
	https:*) echo "` + savedMark + `$arg";;
	esac
done
exit $status
`
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	u := newUI(t, 160, 20)
	u.cfg.DownloadDir = "/videos"
	download := func(want string) {
		t.Helper()
		u.press("ctrl+s")
		u.waitFor(func() bool { return len(u.downloading) == 0 })
		u.expect(want)
	}
	u.press("ctrl+s")
	if len(u.downloading) > 0 {
		t.Error("downloads without a video")
	}
	u.press("/", "x", "enter")
	download("Downloaded Video number 1 to /videos")
	u.press("j")
	download("Download failed: ERROR: not available")
	u.press("j")
	download("Download failed: live streams cannot be downloaded")
	u.press("m", "m", "m")
	download("Downloaded 2 videos to /videos")
	if len(u.tab.marked) > 0 {
		t.Error("still marked")
	}

	v, _ := u.tab.current()
	u.downloading[v.ID] = true
	u.press("ctrl+s")
	u.expect("Already downloading")
	delete(u.downloading, v.ID)

	t.Setenv("PATH", "")
	download("Download failed: " + errNoYTDLP.Error())
}
