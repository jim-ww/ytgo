<p align="center"><img src=".assets/ytgo-logo.png" alt="ytgo" width="200"></p>

# ytgo

A small YouTube client for the terminal. Search for videos, playlists and channels, subscribe and keep playlists without an account: everything is stored locally, and [mpv](https://mpv.io) plays the videos.

![Searching for a video and playing it in the terminal](.assets/preview_v2.gif)

- Subscriptions with a feed of the latest videos, tags to sort them, playlists, watch later and history
- Thumbnails in terminals that support sixel
- Endless mixes from any song, without an account
- A queue to arrange while it plays, audio only playback, and resuming where you stopped
- Import from [FreeTube](https://freetubeapp.io), YouTube and OPML, and export of subscriptions

## Install

Requires mpv and [yt-dlp](https://github.com/yt-dlp/yt-dlp).

```sh
go install github.com/jim-ww/ytgo/v2@latest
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
ytgo -import file...    # import from FreeTube, YouTube or OPML
ytgo -export subs.opml  # export subscriptions, for feed readers or FreeTube
ytgo -version
```

Press `?` for all keys. The most important ones:

| Key | Action |
| --- | --- |
| `/` | search, open a link or `@channel`, or filter the list in other tabs |
| `f`, `ctrl+t` | search only for videos, playlists or channels, or for everything |
| `enter` | play now, then go on with the queue |
| `P` | play the whole list, or the marked videos |
| `e` | add to the queue |
| `J`, `K`, `d`, `D` | in the queue: move down or up, remove, clear |
| `a` | switch between playing video and audio only |
| `v` | play in another quality, once |
| `space`, `x` | pause, stop playback |
| `,`, `.` | go back or skip 10 seconds |
| `-`, `+` | volume |
| `<`, `>` | previous or next video of the queue |
| `1`-`7`, `tab` | switch tab |
| `s` | subscribe to the channel |
| `w`, `p` | add to watch later, to a playlist |
| `ctrl+s` | download with yt-dlp, only the audio in audio only mode; goes on after quitting |
| `m`, `M` | mark videos, for keys like `w`, `p`, `e`, `d` and `ctrl+s` to apply to all marked ones |
| `n` | open an endless mix of videos like the selected one |
| `E` | let the queue go on with a mix when it ends |
| `C` | copy a playlist of YouTube to a local one |
| `esc` | close the channel or playlist |
| `S` | sort subscriptions, history or playlist |
| `c` | open the channel |

### Import

```sh
ytgo -import ~/.config/FreeTube/*.db
ytgo -import subscriptions.csv watch-history.json
```

From FreeTube, this imports subscriptions, history and playlists. Profiles become tags.

From YouTube, it imports the subscriptions and history of a [Google Takeout](https://takeout.google.com) export. Choose JSON as the format of the history there.

## Configuration

Optional, in `~/.config/ytgo/config.json`:

```json
{
  "max_height": 720,
  "cookies_from_browser": "firefox"
}
```

| Option | Default | Description |
| --- | --- | --- |
| `data_path` | `~/.local/share/ytgo/data.json` | subscriptions, playlists and history |
| `thumbnails` | `all` | `all`, `saved` (only those on disk) or `none` |
| `thumb_dir` | `~/.cache/ytgo/thumbnails` | thumbnail cache |
| `thumb_cache_mb` | `200` | its size limit |
| `video_dir` | `~/.cache/ytgo/videos` | watched videos, kept to replay them without loading again |
| `video_cache_mb` | `4096` | their size limit, `0` to keep none; overrides `ytdl-format` of mpv unless `0` |
| `download_dir` | `~/Downloads` | where `ctrl+s` saves videos |
| `max_height` | `1080` | maximum video quality, `0` for no limit |
| `terminal_video` | `false` | play videos inside the terminal |
| `start_tab` | `search` | tab to start in, unless given a search: `search`, `subscriptions`, `playlists`, `history` or `queue` |
| `play_in_background` | `ask` | keep playing after quitting: `ask`, `always` or `never` |
| `resume` | `true` | continue videos where they were stopped |
| `search_history` | `true` | remember searches |
| `videos_per_channel` | `15` | videos of each channel in the feed, up to 15 |
| `feed_sort` | `newest` | `newest`, `oldest`, `views` or `channel`, until you choose another with `S` |
| `hide_watched` | `false` | hide watched videos in the feed |
| `cookies_from_browser` | | browser to take cookies from, e.g. for age-restricted videos |
| `cookies_file` | | the same, from a cookie file |

### Home Manager

With `ytgo.url = "github:jim-ww/ytgo"` in the inputs of your flake:

```nix
{
  imports = [ inputs.ytgo.homeModules.default ];

  programs.ytgo = {
    enable = true;
    settings = {
      max_height = 720;
      cookies_from_browser = "firefox";
    };
  };
}
```

## Donate
If ytgo saves you time or brings you joy, consider a small donation:

**Monero (XMR)**
`83YGRqP8uHed6NeegZQeX9ccCxbzoRHHEEi7pTwk4aqdJZEVXXA6NWtetnsEM2v33zFBBt3Rp6DNhU9qhJEGPspU14yN8t7`

All donations are greatly appreciated and go directly toward keeping the project alive and adding new features.

## License
**ytgo** is free software, licensed under the **GNU General Public License version 3** (GPLv3).

Everyone is free to view, copy, modify, distribute, and run the source code — with the condition that any derivative works are also distributed under the same GPLv3 license (or compatible terms).
This ensures the software remains free for all users forever.

The Go gopher was designed by [Renee French](https://reneefrench.blogspot.com) and is licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The ytgo logo is based on that design.
