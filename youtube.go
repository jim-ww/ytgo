package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	youtubeURL    = "https://www.youtube.com"
	clientVersion = "2.20261222.00.00"
	userAgent     = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"

	// minUnknown is how many entries of a page have to be unknown to suspect
	// that videos are among them. Pages without results hold a message or two.
	minUnknown = 5

	// An opaque filter understood by the API.
	paramsVideosTab = "EgZ2aWRlb3PyBgQKAjoA"
)

// video is an entry of a list. Search results may be of another kind, using the
// same fields for what is alike: Duration for the number of videos in a
// playlist, and for a channel, Channel for its handle and Views for its
// subscribers.
type video struct {
	kind kind // never stored, as the library only has videos

	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Channel     string    `json:"channel"`
	ChannelID   string    `json:"channel_id"`
	Duration    string    `json:"duration"`
	Views       string    `json:"views"`
	Published   string    `json:"published"`             // relative to when it was found, or "" if PublishedAt is exact
	PublishedAt time.Time `json:"published_at,omitzero"` // if known
	Thumbnail   string    `json:"thumbnail"`
	AddedAt     time.Time `json:"added_at,omitzero"`   // in playlists
	WatchedAt   time.Time `json:"watched_at,omitzero"` // in the history
	Position    int       `json:"position,omitzero"`   // to resume at in seconds, in the history
}

func (v video) age() string {
	if v.PublishedAt.IsZero() {
		return v.Published
	}
	return ago(v.PublishedAt, time.Now())
}

type channel struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Tags []string `json:"tags,omitempty"` // of a subscription
}

// page is one batch of results. next continues the listing and is empty on
// the last page.
type page struct {
	videos []video
	next   string
	title  string // of a playlist or channel

	unknown int  // entries that could not be read
	ytdlp   bool // listed by yt-dlp
}

// youtube talks to the JSON API behind the YouTube website and to its feeds.
type youtube struct {
	baseURL string
	client  *http.Client
	cookies []string // options for yt-dlp

	mu     sync.Mutex
	recent map[string]recentPage // by request
}

const (
	maxRecent    = 100
	maxRecentAge = 10 * time.Minute
)

// recentPage is kept for a while, to not request it again when going back and
// forth.
type recentPage struct {
	page page
	at   time.Time
}

// errUnexpected is for answers that hint at a change of the API.
var errUnexpected = errors.New("youtube: unexpected response, ytgo may need an update")

var (
	errOffline = errors.New("no connection to YouTube")
	errBlocked = errors.New("YouTube refused the request")
)

// ytdlpMayHelp returns whether yt-dlp could succeed where ytgo failed with err.
// With a rate limit, asking even more would only make it worse.
func ytdlpMayHelp(err error) bool {
	return errors.Is(err, errUnexpected) || errors.Is(err, errBlocked) || errors.Is(err, errUnavailable)
}

func newYouTube(cfg config) *youtube {
	y := &youtube{baseURL: youtubeURL, client: &http.Client{Timeout: 15 * time.Second}}
	switch {
	case cfg.CookiesFile != "":
		y.cookies = []string{"--cookies", cfg.CookiesFile}
	case cfg.CookiesFromBrowser != "":
		y.cookies = []string{"--cookies-from-browser", cfg.CookiesFromBrowser}
	}
	return y
}

// search returns what matches query, of the given kind. A non-empty token
// fetches a later page.
func (y *youtube) search(ctx context.Context, query string, k kind, token string) (page, error) {
	if token != "" {
		return y.call(ctx, "search", map[string]any{"continuation": token})
	}
	req := map[string]any{"query": query}
	if params := kinds[k].params; params != "" {
		req["params"] = params
	}
	p, err := y.call(ctx, "search", req)
	if ytdlpMayHelp(err) {
		source := fmt.Sprintf("ytsearch%d:%s", ytdlpVideos, query)
		if k == kindPlaylist || k == kindChannel { // it finds nothing else along with videos
			source = youtubeURL + "/results?" + url.Values{"search_query": {query}, "sp": {kinds[k].params}}.Encode()
		}
		if p, err = y.askYTDLP(ctx, source, ytdlpVideos, err); err == nil {
			y.remember("search", req, p)
		}
	}
	return p, err
}

// video returns a page with only the given video.
func (y *youtube) video(ctx context.Context, id string) (page, error) {
	var r struct {
		Status struct {
			Reason string `json:"reason"`
		} `json:"playabilityStatus"`
		Details struct {
			ID        string `json:"videoId"`
			Title     string `json:"title"`
			Seconds   int64  `json:"lengthSeconds,string"`
			ChannelID string `json:"channelId"`
			Author    string `json:"author"`
			Views     int64  `json:"viewCount,string"`
		} `json:"videoDetails"`
		Microformat struct {
			Renderer struct {
				Published time.Time `json:"publishDate"`
			} `json:"playerMicroformatRenderer"`
		} `json:"microformat"`
	}
	err := y.post(ctx, "player", map[string]any{"videoId": id}, &r)
	if errors.Is(err, errOffline) || ctx.Err() != nil {
		return page{}, err
	}
	if d := r.Details; err == nil && d.ID == id && d.Title != "" {
		return page{videos: []video{{
			ID: id, Title: d.Title, Channel: d.Author, ChannelID: d.ChannelID,
			Duration: formatDuration(d.Seconds), Views: formatViews(d.Views), PublishedAt: r.Microformat.Renderer.Published.UTC(),
		}}}, nil
	}
	title, channel, infoErr := y.info(ctx, id)
	switch {
	case infoErr == nil:
		return page{videos: []video{{ID: id, Title: title, Channel: channel}}}, nil
	case r.Status.Reason != "":
		return page{}, fmt.Errorf("youtube: %s", r.Status.Reason)
	}
	return page{}, infoErr
}

// channel returns the channel with the given path, as parseChannel returns it.
func (y *youtube) channel(ctx context.Context, path string) (channel, error) {
	ch := channel{Name: path}
	if id, ok := strings.CutPrefix(path, "channel/"); ok {
		ch.ID = id
	} else {
		var r struct {
			Endpoint struct {
				Browse struct {
					ID string `json:"browseId"`
				} `json:"browseEndpoint"`
			} `json:"endpoint"`
		}
		if err := y.post(ctx, "navigation/resolve_url", map[string]any{"url": youtubeURL + "/" + path}, &r); err != nil {
			return ch, err
		}
		ch.ID = r.Endpoint.Browse.ID
	}
	if !channelID.MatchString(ch.ID) {
		return ch, errNotFound
	}
	// Its page is remembered, so opening it does not load it again. If this
	// fails, that may still find the videos in another way.
	if p, err := y.channelPage(ctx, ch, ""); err == nil && p.title != "" {
		ch.Name = p.title
	}
	return ch, ctx.Err()
}

// channelVideos returns the uploads of a channel, newest first. If its page does
// not load, it gets them in another way.
func (y *youtube) channelVideos(ctx context.Context, ch channel, token string) (page, error) {
	p, err := y.channelPage(ctx, ch, token)
	if err == nil || token != "" || errors.Is(err, errOffline) || ctx.Err() != nil {
		return p, err
	}
	if ytdlpMayHelp(err) {
		if p, err = y.askYTDLP(ctx, youtubeURL+"/channel/"+ch.ID+"/videos", ytdlpVideos, err); err == nil {
			y.remember("browse", channelRequest(ch), p)
		}
	}
	if err != nil {
		if videos, feedErr := y.rss(ctx, "channel_id="+ch.ID, true); feedErr == nil {
			p, err = page{videos: videos}, nil
		}
	}
	return p.of(ch), err
}

func channelRequest(ch channel) map[string]any {
	return map[string]any{"browseId": ch.ID, "params": paramsVideosTab}
}

func (y *youtube) channelPage(ctx context.Context, ch channel, token string) (page, error) {
	req := channelRequest(ch)
	if token != "" {
		req = map[string]any{"continuation": token}
	}
	p, err := y.call(ctx, "browse", req)
	return p.of(ch), err
}

// playlistVideos returns the videos of a playlist on YouTube.
func (y *youtube) playlistVideos(ctx context.Context, id, token string) (page, error) {
	if isMix(id) {
		return y.mix(ctx, id, token)
	}
	if token != "" {
		return y.call(ctx, "browse", map[string]any{"continuation": token})
	}
	req := map[string]any{"browseId": "VL" + id}
	p, err := y.call(ctx, "browse", req)
	if ytdlpMayHelp(err) {
		if p, err = y.askYTDLP(ctx, youtubeURL+"/playlist?list="+id, ytdlpPlaylistVideos, err); err == nil {
			y.remember("browse", req, p)
		}
	}
	return p, err
}

// of sets the channel of all videos, which are not told when listing them.
func (p page) of(ch channel) page {
	for i := range p.videos {
		p.videos[i].Channel, p.videos[i].ChannelID = ch.Name, ch.ID
	}
	return p
}

// info returns the current title and channel name of a video.
func (y *youtube) info(ctx context.Context, id string) (title, channel string, err error) {
	query := url.Values{"format": {"json"}, "url": {video{ID: id}.url()}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, y.baseURL+"/oembed?"+query.Encode(), nil)
	if err != nil {
		return "", "", err
	}
	resp, err := y.do(req)
	switch {
	case errors.Is(err, errNotFound):
		return "", "", errors.New("this video is no longer on YouTube")
	case errors.Is(err, errBlocked): // private, or not to be embedded
		return "", "", errors.New("YouTube gives no details about this video")
	}
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	var v struct {
		Title  string `json:"title"`
		Author string `json:"author_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil || v.Title == "" {
		return "", "", errUnexpected
	}
	return v.Title, v.Author, nil
}

// call makes a request, unless the answer is still known.
func (y *youtube) call(ctx context.Context, endpoint string, body map[string]any) (page, error) {
	if p, ok := y.remembered(endpoint, body); ok {
		return p, nil
	}
	var r response
	if err := y.post(ctx, endpoint, body, &r); err != nil {
		return page{}, err
	}
	p := r.page()
	setDates(p.videos, time.Now())
	if _, more := body["continuation"]; !more {
		if err := r.check(p); err != nil {
			return p, err
		}
	}

	y.remember(endpoint, body, p)
	return p, nil
}

// post makes a request and decodes the answer into result.
func (y *youtube) post(ctx context.Context, endpoint string, body map[string]any, result any) error {
	data, err := json.Marshal(withContext(body))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, y.baseURL+"/youtubei/v1/"+endpoint+"?prettyPrint=false", bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", youtubeURL)
	req.Header.Set("Referer", youtubeURL+"/")
	req.Header.Set("X-YouTube-Client-Name", "1") // WEB
	req.Header.Set("X-YouTube-Client-Version", clientVersion)

	resp, err := y.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w (%w)", errUnexpected, err)
	}
	return nil
}

// withContext returns body along with what every request has to tell.
func withContext(body map[string]any) map[string]any {
	body = maps.Clone(body)
	body["context"] = map[string]any{"client": map[string]string{
		"clientName":    "WEB",
		"clientVersion": clientVersion,
		"hl":            "en",
		"gl":            "US",
	}}
	return body
}

// remembered returns the answer to a request, if it was made a short time ago.
func (y *youtube) remembered(endpoint string, body map[string]any) (page, bool) {
	y.mu.Lock()
	defer y.mu.Unlock()
	known, ok := y.recent[endpoint+fmt.Sprint(body)] // sorted by key
	if !ok || time.Since(known.at) >= maxRecentAge {
		return page{}, false
	}
	known.page.videos = slices.Clone(known.page.videos)
	return known.page, true
}

func (y *youtube) remember(endpoint string, body map[string]any, p page) {
	y.mu.Lock()
	defer y.mu.Unlock()
	if y.recent == nil || len(y.recent) >= maxRecent {
		y.recent = make(map[string]recentPage)
	}
	p.videos = slices.Clone(p.videos)
	y.recent[endpoint+fmt.Sprint(body)] = recentPage{p, time.Now()}
}

// check returns an error if r, a first page, does not look as expected. Without
// it, a change of the API would look like there are no videos.
func (r *response) check(p page) error {
	for _, alert := range r.Alerts {
		if s := alert.Renderer.Text.String(); s != "" && len(r.Contents.Browse.Tabs) == 0 {
			return fmt.Errorf("youtube: %s", s)
		}
	}
	noContents := len(r.Contents.Browse.Tabs) == 0 && len(r.Contents.Search.PrimaryContents.SectionListRenderer.Contents) == 0 &&
		len(r.Contents.Watch.Playlist.Playlist.Contents) == 0
	if noContents || len(p.videos) == 0 && p.unknown >= minUnknown {
		return errUnexpected
	}
	return nil
}

// setBrowserHeaders makes req look like one of the website.
func setBrowserHeaders(req *http.Request) {
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.5")
}

// do sends req and turns unsuccessful responses into errors.
func (y *youtube) do(req *http.Request) (*http.Response, error) {
	setBrowserHeaders(req)
	resp, err := y.client.Do(req)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err // the URL is only noise to the user
		}
		return nil, fmt.Errorf("%w: %w", errOffline, err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return resp, nil
	case http.StatusNotFound:
		err = errNotFound
	case http.StatusBadRequest:
		err = fmt.Errorf("%w (%s)", errUnexpected, resp.Status)
	case http.StatusUnauthorized, http.StatusForbidden:
		err = fmt.Errorf("%w (%s)", errBlocked, resp.Status)
	case http.StatusTooManyRequests:
		err = errRateLimited
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable:
		err = fmt.Errorf("%w: %s", errUnavailable, resp.Status)
	default:
		err = fmt.Errorf("youtube: %s", resp.Status)
	}
	resp.Body.Close()
	return nil, err
}

// The types below mirror the parts of the API responses that hold videos.

type response struct {
	Contents struct {
		Search struct {
			PrimaryContents struct {
				SectionListRenderer struct {
					Contents []item `json:"contents"`
				} `json:"sectionListRenderer"`
			} `json:"primaryContents"`
		} `json:"twoColumnSearchResultsRenderer"`
		Browse struct {
			Tabs []struct {
				TabRenderer struct {
					Content struct {
						RichGridRenderer struct {
							Contents []item `json:"contents"`
						} `json:"richGridRenderer"`
						SectionListRenderer struct {
							Contents []item `json:"contents"`
						} `json:"sectionListRenderer"`
					} `json:"content"`
				} `json:"tabRenderer"`
			} `json:"tabs"`
		} `json:"twoColumnBrowseResultsRenderer"`
		Watch struct {
			Playlist struct {
				Playlist struct {
					Title    string `json:"title"`
					Contents []item `json:"contents"`
				} `json:"playlist"`
			} `json:"playlist"`
		} `json:"twoColumnWatchNextResults"`
	} `json:"contents"`
	Metadata struct {
		Playlist struct {
			Title string `json:"title"`
		} `json:"playlistMetadataRenderer"`
		Channel struct {
			Title string `json:"title"`
		} `json:"channelMetadataRenderer"`
	} `json:"metadata"`
	// Later pages arrive as commands in search and as actions in browse.
	Commands []appendItems `json:"onResponseReceivedCommands"`
	Actions  []appendItems `json:"onResponseReceivedActions"`

	Alerts []struct {
		Renderer struct {
			Text text `json:"text"`
		} `json:"alertRenderer"`
	} `json:"alerts"`
}

type appendItems struct {
	Action struct {
		Items []item `json:"continuationItems"`
	} `json:"appendContinuationItemsAction"`
}

func (r *response) page() page {
	mix := r.Contents.Watch.Playlist.Playlist
	p := page{title: cmp.Or(r.Metadata.Playlist.Title, r.Metadata.Channel.Title, mix.Title)}
	p.add(mix.Contents)
	p.add(r.Contents.Search.PrimaryContents.SectionListRenderer.Contents)
	for _, tab := range r.Contents.Browse.Tabs {
		p.add(tab.TabRenderer.Content.RichGridRenderer.Contents)
		p.add(tab.TabRenderer.Content.SectionListRenderer.Contents)
	}
	for _, c := range append(r.Commands, r.Actions...) {
		p.add(c.Action.Items)
	}
	return p
}

// item is a list entry, of which exactly one field is set.
type item struct {
	Section *struct {
		Contents []item `json:"contents"`
	} `json:"itemSectionRenderer"`
	Rich *struct {
		Content item `json:"content"`
	} `json:"richItemRenderer"`
	Continuation *struct {
		Endpoint struct {
			Command struct {
				Token string `json:"token"`
			} `json:"continuationCommand"`
		} `json:"continuationEndpoint"`
	} `json:"continuationItemRenderer"`
	ContinuationModel *struct {
		Command struct {
			Command struct {
				Command struct {
					Token string `json:"token"`
				} `json:"continuationCommand"`
			} `json:"innertubeCommand"`
		} `json:"continuationCommand"`
	} `json:"continuationItemViewModel"`
	Video    *videoRenderer   `json:"videoRenderer"`
	MixVideo *videoRenderer   `json:"playlistPanelVideoRenderer"`
	Channel  *channelRenderer `json:"channelRenderer"`
	Lockup   *lockup          `json:"lockupViewModel"`
	Card     *artistCard      `json:"officialCardViewModel"`
}

func (p *page) add(items []item) {
	for _, it := range items {
		switch {
		case it.Section != nil:
			p.add(it.Section.Contents)
		case it.Rich != nil:
			p.add([]item{it.Rich.Content})
		case it.Continuation != nil:
			p.next = it.Continuation.Endpoint.Command.Token
		case it.ContinuationModel != nil:
			p.next = it.ContinuationModel.Command.Command.Command.Token
		case it.Video != nil:
			p.addVideo(it.Video.video())
		case it.Channel != nil:
			p.addVideo(it.Channel.video())
		case it.MixVideo != nil:
			p.addVideo(it.MixVideo.video())
		case it.Lockup != nil && it.Lockup.Type == "LOCKUP_CONTENT_TYPE_VIDEO":
			p.addVideo(it.Lockup.video())
		case it.Lockup != nil && it.Lockup.Image.Collection != nil:
			p.addVideo(it.Lockup.playlist())
		case it.Card != nil:
			p.addVideo(it.Card.channel())
			for _, shelf := range it.Card.Contents {
				for _, it := range shelf.Shelf.Items {
					// Its videos are among the other results, if they match.
					if it.Lockup != nil && it.Lockup.Image.Collection != nil {
						p.addVideo(it.Lockup.playlist())
					}
				}
			}
		default:
			p.unknown++
		}
	}
}

var videoID = regexp.MustCompile(`^[\w-]{11}$`)

// addVideo drops entries with malformed IDs, which end up in file names and
// mpv arguments.
func (p *page) addVideo(v video) {
	if v.hasValidID() {
		p.videos = append(p.videos, v)
	} else {
		p.unknown++
	}
}

// text is a string, given either whole or as a series of runs.
type text struct {
	Simple string `json:"simpleText"`
	Runs   []struct {
		Text     string `json:"text"`
		Endpoint struct {
			Browse struct {
				ID string `json:"browseId"`
			} `json:"browseEndpoint"`
		} `json:"navigationEndpoint"`
	} `json:"runs"`
}

func (t text) String() string {
	var b strings.Builder
	b.WriteString(t.Simple)
	for _, r := range t.Runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

type images []struct {
	URL string `json:"url"`
}

// largest returns the last URL, as sizes are listed in ascending order.
func (i images) largest() string {
	if len(i) == 0 {
		return ""
	}
	return i[len(i)-1].URL
}

// videoRenderer is a video as found in search results and mixes.
type videoRenderer struct {
	ID        string `json:"videoId"`
	Title     text   `json:"title"`
	Channel   text   `json:"longBylineText"`
	Length    text   `json:"lengthText"`
	Views     text   `json:"viewCountText"`
	Published text   `json:"publishedTimeText"`
	Thumbnail struct {
		Images images `json:"thumbnails"`
	} `json:"thumbnail"`
}

func (r *videoRenderer) video() video {
	v := video{
		ID:        r.ID,
		Title:     r.Title.String(),
		Channel:   r.Channel.String(),
		Duration:  r.Length.String(),
		Views:     r.Views.String(),
		Published: r.Published.String(),
		Thumbnail: r.Thumbnail.Images.largest(),
	}
	if len(r.Channel.Runs) > 0 {
		v.ChannelID = r.Channel.Runs[0].Endpoint.Browse.ID
	}
	return v
}

// channelRenderer is a channel as found in search results.
type channelRenderer struct {
	ID        string `json:"channelId"`
	Title     text   `json:"title"`
	Thumbnail struct {
		Images images `json:"thumbnails"`
	} `json:"thumbnail"`
	// Despite their names, these usually hold the subscribers and the handle.
	Videos      text `json:"videoCountText"`
	Subscribers text `json:"subscriberCountText"`
}

func (r *channelRenderer) video() video {
	return channelEntry(r.ID, r.Title.String(), r.Thumbnail.Images, r.Videos.String(), r.Subscribers.String())
}

// channelEntry returns a channel as an entry of a list. Of the details, it finds
// the handle and the subscribers.
func channelEntry(id, name string, avatar images, details ...string) video {
	v := video{kind: kindChannel, ID: id, Title: name, ChannelID: id, Thumbnail: avatar.largest()}
	for _, s := range details {
		switch {
		case strings.HasPrefix(s, "@"):
			v.Channel = s
		case strings.Contains(s, "subscriber"):
			v.Views = s
		}
	}
	return v
}

// artistCard is what a search for a musician shows first, with their channel and
// mix.
type artistCard struct {
	Header struct {
		Model struct {
			Title struct {
				Model struct {
					Text content `json:"text"`
				} `json:"dynamicTextViewModel"`
			} `json:"title"`
			Image struct {
				Model struct {
					Image struct {
						Sources images `json:"sources"`
					} `json:"image"`
				} `json:"contentPreviewImageViewModel"`
			} `json:"image"`
			Metadata metadataRows `json:"metadata"`
			Renderer struct {
				Command struct {
					OnTap struct {
						Command struct {
							Browse struct {
								ID string `json:"browseId"`
							} `json:"browseEndpoint"`
						} `json:"innertubeCommand"`
					} `json:"onTap"`
				} `json:"commandContext"`
			} `json:"rendererContext"`
		} `json:"pageHeaderViewModel"`
	} `json:"header"`
	Contents []struct {
		Shelf struct {
			Items []item `json:"items"`
		} `json:"horizontalShelfViewModel"`
	} `json:"contents"`
}

func (c *artistCard) channel() video {
	h := &c.Header.Model
	var details []string
	for _, row := range h.Metadata.Model.Rows {
		for _, part := range row.Parts {
			details = append(details, part.Text.Content)
		}
	}
	// The name may end in the space for a badge.
	name := strings.TrimSpace(h.Title.Model.Text.Content)
	return channelEntry(h.Renderer.Command.OnTap.Command.Browse.ID, name, h.Image.Model.Image.Sources, details...)
}

type metadataRows struct {
	Model struct {
		Rows []struct {
			Parts []struct {
				Text content `json:"text"`
			} `json:"metadataParts"`
		} `json:"metadataRows"`
	} `json:"contentMetadataViewModel"`
}

// lockup is a video as found on the pages of channels and playlists, or a
// playlist as found in search results. Courses and podcasts are playlists too.
type lockup struct {
	ID    string `json:"contentId"`
	Type  string `json:"contentType"`
	Image struct {
		Thumbnail  lockupThumbnail `json:"thumbnailViewModel"`
		Collection *struct {
			Primary struct {
				Thumbnail lockupThumbnail `json:"thumbnailViewModel"`
			} `json:"primaryThumbnail"`
		} `json:"collectionThumbnailViewModel"` // of a playlist
	} `json:"contentImage"`
	Metadata struct {
		Model struct {
			Title    content      `json:"title"`
			Metadata metadataRows `json:"metadata"`
		} `json:"lockupMetadataViewModel"`
	} `json:"metadata"`
}

type lockupThumbnail struct {
	Image struct {
		Sources images `json:"sources"`
	} `json:"image"`
	Overlays []struct {
		Bottom struct {
			Badges []badge `json:"badges"`
		} `json:"thumbnailBottomOverlayViewModel"`
		Badge struct {
			Badges []badge `json:"thumbnailBadges"`
		} `json:"thumbnailOverlayBadgeViewModel"`
	} `json:"overlays"`
}

type badge struct {
	Model struct {
		Text string `json:"text"`
	} `json:"thumbnailBadgeViewModel"`
}

// badge returns the text on the thumbnail, or "" if there is none.
func (t *lockupThumbnail) badge() string {
	s := ""
	for _, o := range t.Overlays {
		for _, b := range append(o.Bottom.Badges, o.Badge.Badges...) {
			s = b.Model.Text
		}
	}
	return s
}

type content struct {
	Content  string `json:"content"`
	Commands []struct {
		OnTap struct {
			Command struct {
				Browse struct {
					ID string `json:"browseId"`
				} `json:"browseEndpoint"`
			} `json:"innertubeCommand"`
		} `json:"onTap"`
	} `json:"commandRuns"`
}

// channel returns the channel that c is a link to, or an empty one.
func (c content) channel() channel {
	for _, command := range c.Commands {
		if id := command.OnTap.Command.Browse.ID; strings.HasPrefix(id, "UC") {
			return channel{ID: id, Name: c.Content}
		}
	}
	return channel{}
}

// channel returns the one whose video it is. Those on the page of a channel do
// not tell.
func (l *lockup) channel() channel {
	for _, row := range l.Metadata.Model.Metadata.Model.Rows {
		for _, part := range row.Parts {
			if ch := part.Text.channel(); ch.ID != "" {
				return ch
			}
		}
	}
	return channel{}
}

func (l *lockup) playlist() video {
	ch, thumbnail := l.channel(), &l.Image.Collection.Primary.Thumbnail
	size := thumbnail.badge()
	if isMix(l.ID) {
		size = "" // it has none
	}
	return video{
		kind:      kindPlaylist,
		ID:        l.ID,
		Title:     l.Metadata.Model.Title.Content,
		Channel:   ch.Name,
		ChannelID: ch.ID,
		Duration:  size,
		Thumbnail: thumbnail.Image.Sources.largest(),
	}
}

func (l *lockup) video() video {
	ch := l.channel()
	v := video{
		ID:        l.ID,
		Channel:   ch.Name,
		ChannelID: ch.ID,
		Title:     l.Metadata.Model.Title.Content,
		Duration:  l.Image.Thumbnail.badge(),
		Thumbnail: l.Image.Thumbnail.Image.Sources.largest(),
	}
	// The last row reads "13K", "2y ago".
	if rows := l.Metadata.Model.Metadata.Model.Rows; len(rows) > 0 {
		parts := rows[len(rows)-1].Parts
		if len(parts) > 0 {
			v.Views = parts[0].Text.Content
			if v.Views != "" && !strings.Contains(v.Views, " ") {
				v.Views += " views"
			}
		}
		if len(parts) > 1 {
			v.Published = parts[1].Text.Content
		}
	}
	return v
}
