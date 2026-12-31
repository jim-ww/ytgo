<p align="center"><img src=".assets/ytgo-logo.png" alt="ytgo" width="200"></p>

# ytgo

A small YouTube client for the terminal. Search, subscribe and keep playlists without an account: everything is stored locally, and [mpv](https://mpv.io) plays the videos.

![Searching for a video and playing it in the terminal](.assets/preview_v2.gif)

- Subscriptions with a feed of the latest videos, tags to sort them, playlists, watch later and history
- Thumbnails in terminals that support sixel
- Audio only playback, playing whole lists, and resuming where you stopped
- Import from [FreeTube](https://freetubeapp.io), including watch positions

## Install

Requires mpv and [yt-dlp](https://github.com/yt-dlp/yt-dlp).

```sh
go install github.com/jim-ww/ytgo@latest
```

or, with Nix, which brings both along:

```sh
nix run github:jim-ww/ytgo
```

## Usage

```sh
ytgo                    # start with an empty search
ytgo lofi hip hop       # search right away
ytgo -t                 # play videos inside the terminal
ytgo -config work.json  # use another config file
ytgo -import file...    # import from FreeTube and exit
ytgo -version
```

Press `?` for all keys. The most important ones:

| Key | Action |
| --- | --- |
| `/` | search, or filter the list in other tabs |
| `enter`, `a` | play video, play audio only |
| `P`, `A` | play the video and all below it, audio only |
| `x` | stop playback |
| `1`-`5`, `tab` | switch tab |
| `s`, `t` | subscribe to the channel, tag it |
| `T`, `S`, `H`, `r` | in the subscriptions: choose a tag, sort, hide watched, refresh |
| `w`, `p` | add to watch later, to a playlist |
| `o` | open a subscribed channel, or another playlist |
| `u` | undo the last removal, also of a subscription |
| `c` | open the channel of the video |
| `y` | copy the link |

Copying is up to the terminal. Inside tmux it needs `set -s set-clipboard on`.

### Import from FreeTube

```sh
ytgo -import ~/.config/FreeTube/*.db
```

This takes over subscriptions, history and playlists, either from the data directory of FreeTube or from files it exported. Profiles become tags. Importing again only adds what is new.

### Saved videos

A video that has loaded completely while you watched it is kept, marked with `↓`, and plays from the disk the next time, also without a connection. The least recently played ones are deleted to stay within `video_cache_mb`, and a single one may take up to half of it.

Videos are not kept if you resume them or skip ahead of what has loaded, or if YouTube does not offer them as VP9, the only format mpv can save. ytgo prefers that format, so with this on it overrides `ytdl-format` in your `mpv.conf`.

### Requests to YouTube

ytgo makes as few requests as it can. The feed of a channel is checked when you open the subscriptions, every 1 to 24 hours depending on how often the channel has new videos. `r` checks all of them, at most every 15 minutes. Searches and channel pages are remembered for 10 minutes. History and playlists are stored on your disk, so browsing them only loads thumbnails that are missing. `r` loads the title and thumbnail of the selected video again.

If YouTube changes in a way ytgo does not understand, it lets yt-dlp search instead and says "via yt-dlp", so keep that up to date. `YTGO_LIVE=1 go test -run TestLive -v .` shows what currently works.

## Configuration

ytgo reads `~/.config/ytgo/config.json`, or the file given with `-config`. All options are optional:

```json
{
  "data_path": "~/.local/share/ytgo/data.json",
  "thumb_dir": "~/.cache/ytgo/thumbnails",
  "thumb_cache_mb": 200,
  "thumbnails": "all",
  "terminal_video": false,
  "search_history": true,
  "resume": true,
  "max_height": 1080,
  "video_dir": "~/.cache/ytgo/videos",
  "video_cache_mb": 4096,
  "videos_per_channel": 15,
  "feed_sort": "newest",
  "hide_watched": false,
  "cookies_from_browser": "firefox"
}
```

| Option | Default | Description |
| --- | --- | --- |
| `data_path` | `~/.local/share/ytgo/data.json` | subscriptions, playlists, history and searches |
| `thumb_dir` | `~/.cache/ytgo/thumbnails` | downloaded thumbnails |
| `thumb_cache_mb` | `200` | how many to keep, besides those of your history and playlists, which always stay |
| `thumbnails` | `all` | `all`, `saved` to only show those on the disk, or `none` |
| `terminal_video` | `false` | play videos inside the terminal, like `-t` |
| `search_history` | `true` | remember searches, to recall them with `↑` and complete them with `tab` |
| `resume` | `true` | continue videos where they were stopped |
| `max_height` | | play videos in at most this quality, e.g. `720` |
| `video_dir` | `~/.cache/ytgo/videos` | where to keep watched videos |
| `video_cache_mb` | `4096` | how many to keep, `0` for none |
| `videos_per_channel` | `15` | how many videos of each channel the feed shows, up to 15 |
| `feed_sort` | `newest` | initial order of the feed: `newest`, `views` or `channel` |
| `hide_watched` | `false` | leave videos you watched to the end out of the feed, switch with `H` |
| `cookies_from_browser` | | play videos with the cookies of this browser, as in `yt-dlp --cookies-from-browser` |
| `cookies_file` | | the same with a cookie file in Netscape format, which yt-dlp also updates |

Cookies are only needed for videos that YouTube does not play without an account, such as age-restricted ones. They are used by yt-dlp only, not for the searches ytgo makes itself. Set at most one of the two options.

## Donate
If ytgo saves you time or brings you joy, consider a small donation:

**Monero (XMR)**
`83YGRqP8uHed6NeegZQeX9ccCxbzoRHHEEi7pTwk4aqdJZEVXXA6NWtetnsEM2v33zFBBt3Rp6DNhU9qhJEGPspU14yN8t7`

All donations are greatly appreciated and go directly toward keeping the project alive and adding new features.

## License

[GPL-3.0](LICENSE)
