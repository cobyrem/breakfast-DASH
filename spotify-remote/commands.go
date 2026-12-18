package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// run executes one command and writes a short, speakable reply to out.
func (c *Client) run(ctx context.Context, args []string, out io.Writer) error {
	cmd := strings.ToLower(args[0])
	rest := args[1:]
	text := strings.TrimSpace(strings.Join(rest, " "))
	need := func(what string) error {
		if text == "" {
			return fmt.Errorf("say which %s, e.g. `spot %s <name>`", what, cmd)
		}
		return nil
	}
	say := func(format string, a ...any) error {
		fmt.Fprintf(out, format+"\n", a...)
		return nil
	}

	switch cmd {
	case "status", "now", "current":
		return c.cmdStatus(ctx, out)

	case "play", "resume":
		if text == "" {
			if err := c.playerCmd(ctx, http.MethodPut, "/me/player/play", nil, nil); err != nil {
				if isRestriction(err) {
					return say("Already playing.")
				}
				return err
			}
			return say("Playing.")
		}
		if uri := toURI(text); uri != "" {
			if err := c.playURI(ctx, uri); err != nil {
				return err
			}
			return say("Playing %s.", uri)
		}
		if p := c.shortcut(text); p != nil { // "play discover weekly"
			if err := c.playURI(ctx, p.URI); err != nil {
				return err
			}
			return say("Playing %s.", p.Describe())
		}
		return c.playAny(ctx, text, out)

	case "say": // say [--quiet] <request>
		quiet := len(rest) > 0 && rest[0] == "--quiet"
		if quiet {
			text = strings.TrimSpace(strings.Join(rest[1:], " "))
		}
		if err := need("request"); err != nil {
			return err
		}
		return c.cmdSay(ctx, text, quiet, out)

	case "some": // "play some X": the artist if X names one, else a playlist (lofi, chill, 90s rock)
		if err := need("artist or genre"); err != nil {
			return err
		}
		return c.playSome(ctx, text, out)

	case "songby": // songby <title> <artist>, used by "say" for "X by Y"
		if len(rest) != 2 {
			return errors.New("usage: spot songby <title> <artist>")
		}
		return c.playSongBy(ctx, rest[0], rest[1], out)

	case "pause", "stop":
		if err := c.playerCmd(ctx, http.MethodPut, "/me/player/pause", nil, nil); err != nil {
			if isRestriction(err) {
				return say("Already paused.")
			}
			return err
		}
		return say("Paused.")

	case "toggle", "playpause":
		s, err := c.state(ctx)
		if err != nil {
			return err
		}
		if s != nil && s.IsPlaying {
			return c.run(ctx, []string{"pause"}, out)
		}
		return c.run(ctx, []string{"play"}, out)

	case "next", "skip":
		if err := c.playerCmd(ctx, http.MethodPost, "/me/player/next", nil, nil); err != nil {
			return err
		}
		return say("Skipped to the next track.")

	case "prev", "previous", "back":
		if err := c.playerCmd(ctx, http.MethodPost, "/me/player/previous", nil, nil); err != nil {
			return err
		}
		return say("Went back to the previous track.")

	case "shuffle":
		on, err := c.onOff(ctx, text, func(s *PlaybackState) bool { return !s.ShuffleState })
		if err != nil {
			return err
		}
		if err := c.playerCmd(ctx, http.MethodPut, "/me/player/shuffle", url.Values{"state": {strconv.FormatBool(on)}}, nil); err != nil {
			return err
		}
		return say("Shuffle %s.", map[bool]string{true: "on", false: "off"}[on])

	case "repeat":
		mode, err := c.repeatMode(ctx, text)
		if err != nil {
			return err
		}
		if err := c.playerCmd(ctx, http.MethodPut, "/me/player/repeat", url.Values{"state": {mode}}, nil); err != nil {
			return err
		}
		return say("Repeat %s.", map[string]string{"off": "off", "track": "this song", "context": "the playlist/album"}[mode])

	case "volume", "vol":
		return c.cmdVolume(ctx, text, out)

	case "song", "track":
		if err := need("song"); err != nil {
			return err
		}
		return c.playSearch(ctx, text, "track", out)
	case "artist":
		if err := need("artist"); err != nil {
			return err
		}
		return c.playSearch(ctx, text, "artist", out)
	case "album":
		if err := need("album"); err != nil {
			return err
		}
		return c.playSearch(ctx, text, "album", out)
	case "podcast", "show":
		if err := need("podcast"); err != nil {
			return err
		}
		return c.playSearch(ctx, text, "show", out)
	case "episode":
		if err := need("episode"); err != nil {
			return err
		}
		return c.playSearch(ctx, text, "episode", out)
	case "audiobook", "book":
		if err := need("audiobook"); err != nil {
			return err
		}
		return c.playSearch(ctx, text, "audiobook", out)
	case "playlist":
		if err := need("playlist"); err != nil {
			return err
		}
		pl, err := c.findPlaylist(ctx, text)
		if err != nil {
			return err
		}
		if err := c.playURI(ctx, pl.URI); err != nil {
			return err
		}
		return say("Playing %s.", pl.Describe())

	case "liked", "likes", "liked-songs":
		return c.cmdLiked(ctx, out)

	case "dj":
		if err := c.playURI(ctx, djURI); err != nil {
			return err
		}
		return say("Playing your DJ.")

	case "queue":
		return c.cmdQueue(ctx, out)

	case "add", "enqueue":
		if err := need("song"); err != nil {
			return err
		}
		uri, label := toURI(text), ""
		if uri == "" {
			it, err := c.searchOne(ctx, text, "track")
			if err != nil {
				return err
			}
			uri, label = it.URI, it.Describe()
		} else {
			label = uri
		}
		if err := c.playerCmd(ctx, http.MethodPost, "/me/player/queue", url.Values{"uri": {uri}}, nil); err != nil {
			return err
		}
		return say("Added %s to the queue.", label)

	case "search", "find":
		return c.cmdSearch(ctx, rest, out)

	case "recent", "history":
		var r struct {
			Items []struct {
				Track *Item `json:"track"`
			} `json:"items"`
		}
		if err := c.do(ctx, http.MethodGet, "/me/player/recently-played", url.Values{"limit": {"10"}}, nil, &r); err != nil {
			return err
		}
		var items []*Item
		for _, x := range r.Items {
			items = append(items, x.Track)
		}
		return printList(out, "Recently played:", items, false)

	case "like", "save", "unlike", "unsave", "remove-like":
		return c.cmdLike(ctx, cmd == "like" || cmd == "save", text, out)

	case "playlists", "my-playlists":
		pls, err := c.myPlaylists(ctx)
		if err != nil {
			return err
		}
		return printList(out, "Your playlists:", pls, false)

	case "newplaylist", "new-playlist", "create-playlist":
		if err := need("name"); err != nil {
			return err
		}
		pl, err := c.createPlaylist(ctx, text)
		if err != nil {
			return err
		}
		return say("Created playlist %q.", pl.Name)

	case "addto", "add-to":
		return c.cmdPlaylistEdit(ctx, true, rest, out)
	case "removefrom", "remove-from":
		return c.cmdPlaylistEdit(ctx, false, rest, out)

	case "top":
		kind := "tracks"
		if strings.HasPrefix(strings.ToLower(text), "artist") {
			kind = "artists"
		}
		var r struct {
			Items []*Item `json:"items"`
		}
		if err := c.do(ctx, http.MethodGet, "/me/top/"+kind, url.Values{"limit": {"10"}, "time_range": {"medium_term"}}, nil, &r); err != nil {
			return err
		}
		return printList(out, "Your top "+kind+" (last 6 months):", r.Items, false)

	case "following", "artists", "followed":
		var r struct {
			Artists struct {
				Items []*Item `json:"items"`
			} `json:"artists"`
		}
		if err := c.do(ctx, http.MethodGet, "/me/following", url.Values{"type": {"artist"}, "limit": {"20"}}, nil, &r); err != nil {
			return err
		}
		return printList(out, "Artists you follow:", r.Artists.Items, false)

	case "albums", "saved-albums":
		var r struct {
			Items []struct {
				Album *Item `json:"album"`
			} `json:"items"`
		}
		if err := c.do(ctx, http.MethodGet, "/me/albums", url.Values{"limit": {"20"}}, nil, &r); err != nil {
			return err
		}
		var items []*Item
		for _, x := range r.Items {
			items = append(items, x.Album)
		}
		return printList(out, "Your saved albums:", items, false)

	case "shows", "podcasts", "saved-shows":
		var r struct {
			Items []struct {
				Show *Item `json:"show"`
			} `json:"items"`
		}
		if err := c.do(ctx, http.MethodGet, "/me/shows", url.Values{"limit": {"20"}}, nil, &r); err != nil {
			return err
		}
		var items []*Item
		for _, x := range r.Items {
			items = append(items, x.Show)
		}
		return printList(out, "Your podcasts:", items, false)

	case "devices":
		devs, err := c.devices(ctx)
		if err != nil {
			return err
		}
		if len(devs) == 0 {
			return errNoDevice
		}
		fmt.Fprintln(out, "Spotify devices:")
		for _, d := range devs {
			var notes []string
			if d.IsActive {
				notes = append(notes, "active")
			}
			if !d.SupportsVolume {
				notes = append(notes, "no remote volume")
			}
			if d.IsRestricted {
				notes = append(notes, "can't be controlled")
			}
			extra := ""
			if len(notes) > 0 {
				extra = " (" + strings.Join(notes, ", ") + ")"
			}
			fmt.Fprintf(out, "- %s [%s]%s\n", d.Name, d.Type, extra)
		}
		return nil

	case "transfer", "switch", "move":
		if err := need("device"); err != nil {
			return err
		}
		devs, err := c.devices(ctx)
		if err != nil {
			return err
		}
		var dev *Device
		for i := range devs {
			if strings.Contains(strings.ToLower(devs[i].Name), strings.ToLower(text)) {
				dev = &devs[i]
				break
			}
		}
		if dev == nil {
			return fmt.Errorf("no Spotify device named %q is online (run `spot devices`)", text)
		}
		if err := c.do(ctx, http.MethodPut, "/me/player", nil, map[string]any{"device_ids": []string{dev.ID}, "play": true}, nil); err != nil {
			return err
		}
		return say("Moved playback to %s.", dev.Name)
	}
	return fmt.Errorf("unknown command %q (run `spot help`)", cmd)
}

func isRestriction(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusForbidden && strings.Contains(strings.ToLower(ae.Message), "restriction")
}

func (c *Client) cmdStatus(ctx context.Context, out io.Writer) error {
	s, err := c.state(ctx)
	if err != nil {
		return err
	}
	if s == nil || s.Item == nil {
		fmt.Fprintln(out, "Nothing is playing right now.")
		return nil
	}
	verb := "Paused"
	if s.IsPlaying {
		verb = "Playing"
	}
	where := ""
	if s.Device != nil {
		where = " on " + s.Device.Name
	}
	fmt.Fprintf(out, "%s %s%s (%s of %s). Shuffle %s, repeat %s.\n", verb, s.Item.Describe(), where,
		clock(s.ProgressMS), clock(s.Item.DurationMS),
		map[bool]string{true: "on", false: "off"}[s.ShuffleState], s.RepeatState)
	return nil
}

func clock(ms int) string {
	sec := ms / 1000
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// onOff reads "on"/"off" from text; with no text it uses flip on the current state.
func (c *Client) onOff(ctx context.Context, text string, flip func(*PlaybackState) bool) (bool, error) {
	switch strings.ToLower(text) {
	case "on", "true", "yes", "1":
		return true, nil
	case "off", "false", "no", "0":
		return false, nil
	case "":
		s, err := c.state(ctx)
		if err != nil {
			return false, err
		}
		if s == nil {
			return true, nil
		}
		return flip(s), nil
	}
	return false, fmt.Errorf("say on or off, not %q", text)
}

func (c *Client) repeatMode(ctx context.Context, text string) (string, error) {
	switch strings.ToLower(text) {
	case "off", "none", "no":
		return "off", nil
	case "track", "song", "one", "this":
		return "track", nil
	case "all", "on", "playlist", "album", "context":
		return "context", nil
	case "":
		s, err := c.state(ctx)
		if err != nil {
			return "", err
		}
		if s == nil {
			return "context", nil
		}
		return map[string]string{"off": "context", "context": "track", "track": "off"}[s.RepeatState], nil
	}
	return "", fmt.Errorf("say off, track or all, not %q", text)
}

func (c *Client) cmdVolume(ctx context.Context, text string, out io.Writer) error {
	text = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(text)), "%")
	s, err := c.state(ctx)
	if err != nil {
		return err
	}
	if s != nil && s.Device != nil && !s.Device.SupportsVolume {
		return fmt.Errorf("%s doesn't let apps change its volume. Use the phone or car volume buttons", s.Device.Name)
	}
	cur := 50
	if s != nil && s.Device != nil && s.Device.VolumePercent != nil {
		cur = *s.Device.VolumePercent
	}
	var vol int
	switch text {
	case "up", "louder", "+":
		vol = cur + 10
	case "down", "quieter", "softer", "-":
		vol = cur - 10
	case "":
		fmt.Fprintf(out, "Volume is %d%%.\n", cur)
		return nil
	default:
		n, err := strconv.Atoi(text)
		if err != nil {
			return fmt.Errorf("volume must be 0-100, up or down, not %q", text)
		}
		vol = n
	}
	vol = max(0, min(100, vol))
	if err := c.playerCmd(ctx, http.MethodPut, "/me/player/volume", url.Values{"volume_percent": {strconv.Itoa(vol)}}, nil); err != nil {
		return err
	}
	fmt.Fprintf(out, "Volume %d%%.\n", vol)
	return nil
}

// --- searching and playing ---

func (c *Client) search(ctx context.Context, query, typ string, limit int) ([]*Item, error) {
	if limit < 1 || limit > 10 { // 10 is the 2026 maximum for personal apps
		limit = 10
	}
	q := url.Values{"q": {query}, "type": {typ}, "limit": {strconv.Itoa(limit)}}
	var r map[string]struct {
		Items []*Item `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/search", q, nil, &r); err != nil {
		return nil, err
	}
	var items []*Item
	for _, it := range r[typ+"s"].Items {
		if it != nil && it.URI != "" { // Spotify sometimes returns null entries
			items = append(items, it)
		}
	}
	return items, nil
}

var typeWords = map[string]string{"track": "song", "show": "podcast"}

func (c *Client) searchOne(ctx context.Context, query, typ string) (*Item, error) {
	items, err := c.search(ctx, query, typ, 1)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		word := typ
		if w, ok := typeWords[typ]; ok {
			word = w
		}
		return nil, fmt.Errorf("couldn't find a %s matching %q", word, query)
	}
	return items[0], nil
}

// playSearch finds the best match of the given type and plays it.
func (c *Client) playSearch(ctx context.Context, query, typ string, out io.Writer) error {
	it, err := c.searchOne(ctx, query, typ)
	if err != nil {
		return err
	}
	if typ == "track" {
		return c.playTrack(ctx, it, out)
	}
	if err := c.playURI(ctx, it.URI); err != nil {
		return err
	}
	fmt.Fprintf(out, "Playing %s.\n", it.Describe())
	return nil
}

// playAny plays an artist if the words are exactly an artist's name
// ("play kendrick lamar"), otherwise the best-matching song. One search call.
func (c *Client) playAny(ctx context.Context, query string, out io.Writer) error {
	q := url.Values{"q": {query}, "type": {"artist,track"}, "limit": {"1"}}
	var r struct {
		Artists struct {
			Items []*Item `json:"items"`
		} `json:"artists"`
		Tracks struct {
			Items []*Item `json:"items"`
		} `json:"tracks"`
	}
	if err := c.do(ctx, http.MethodGet, "/search", q, nil, &r); err != nil {
		return err
	}
	var artist, track *Item
	artist = firstItem(r.Artists.Items)
	track = firstItem(r.Tracks.Items)
	strip := func(s string) string { return strings.TrimPrefix(normalize(s), "the ") }
	if artist != nil && (track == nil || strip(artist.Name) == strip(query)) {
		if err := c.playURI(ctx, artist.URI); err != nil {
			return err
		}
		fmt.Fprintf(out, "Playing %s.\n", artist.Describe())
		return nil
	}
	if track == nil {
		return fmt.Errorf("couldn't find anything matching %q", query)
	}
	return c.playTrack(ctx, track, out)
}

// Words that describe a mood or genre rather than an artist.
var moodWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`lofi lo fi chill chillhop jazz rock rap hip hop hiphop country pop edm workout gym
		study studying sleep sleeping classical rnb r b soul funk blues reggae latin gospel indie metal punk
		house techno trance dubstep dance party focus sad happy love romantic acoustic piano ambient oldies
		alternative alt trap drill afrobeats kpop k christmas holiday summer winter road trip driving drive
		throwback throwbacks hits top new old music songs vibes vibe beats tunes mix upbeat mellow relaxing
		calm energetic hype motivation motivational instrumental 60s 70s 80s 90s 2000s 2010s 2020s
		sixties seventies eighties nineties grunge emo folk bluegrass disco lounge coffee morning night
		feel good feelgood rainy day background electronic orchestral soundtrack movie anime gaming`) {
		moodWords[w] = true
	}
}

func isMood(query string) bool {
	words := strings.Fields(normalize(query))
	for _, w := range words {
		if !moodWords[w] {
			return false
		}
	}
	return len(words) > 0
}

// firstItem skips the null entries Spotify sometimes puts in search results.
func firstItem(items []*Item) *Item {
	for _, it := range items {
		if it != nil && it.URI != "" {
			return it
		}
	}
	return nil
}

func artistMatches(name, query string) bool {
	n := strings.TrimPrefix(normalize(name), "the ")
	q := strings.TrimPrefix(normalize(query), "the ")
	return n == q || strings.HasPrefix(n, q+" ") // "kendrick" -> Kendrick Lamar
}

// playSome handles "play some X": X is an artist ("some drake", "some kendrick")
// or a mood/genre ("some lofi", "something chill"), played as a playlist.
func (c *Client) playSome(ctx context.Context, query string, out io.Writer) error {
	q := url.Values{"q": {query}, "type": {"artist,playlist"}, "limit": {"1"}}
	var r struct {
		Artists struct {
			Items []*Item `json:"items"`
		} `json:"artists"`
		Playlists struct {
			Items []*Item `json:"items"`
		} `json:"playlists"`
	}
	if err := c.do(ctx, http.MethodGet, "/search", q, nil, &r); err != nil {
		return err
	}
	var artist, playlist *Item
	artist = firstItem(r.Artists.Items)
	playlist = firstItem(r.Playlists.Items)
	pick := playlist
	if artist != nil && (playlist == nil || (!isMood(query) && artistMatches(artist.Name, query))) {
		pick = artist
	}
	if pick == nil {
		return fmt.Errorf("couldn't find anything matching %q", query)
	}
	if err := c.playURI(ctx, pick.URI); err != nil {
		return err
	}
	fmt.Fprintf(out, "Playing %s.\n", pick.Describe())
	return nil
}

// playSongBy handles "<title> by <artist>": an exact field search first, then
// the whole phrase (so "stand by me" still works).
func (c *Client) playSongBy(ctx context.Context, title, artist string, out io.Writer) error {
	items, err := c.search(ctx, fmt.Sprintf("track:%q artist:%q", title, artist), "track", 1)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return c.playSearch(ctx, title+" by "+artist, "track", out)
	}
	return c.playTrack(ctx, items[0], out)
}

// playTrack plays a song inside its album, so "next" keeps going.
func (c *Client) playTrack(ctx context.Context, it *Item, out io.Writer) error {
	var err error
	if it.Album != nil && it.Album.URI != "" {
		err = c.playerCmd(ctx, http.MethodPut, "/me/player/play", nil,
			map[string]any{"context_uri": it.Album.URI, "offset": map[string]string{"uri": it.URI}})
	} else {
		err = c.playURI(ctx, it.URI)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Playing %s.\n", it.Describe())
	return nil
}

// djURI is Spotify's DJ. The ID is the same for every account. Spotify doesn't
// document it, but playing it as a playlist starts DJ (tested on iPhone, Dec 2026).
const djURI = "spotify:playlist:37i9dQZF1EYkqdzj48dyYq"

// playURI plays a single track/episode, or a whole album/artist/playlist/show.
func (c *Client) playURI(ctx context.Context, uri string) error {
	body := map[string]any{"context_uri": uri}
	if k := uriKind(uri); k == "track" || k == "episode" {
		body = map[string]any{"uris": []string{uri}}
	}
	return c.playerCmd(ctx, http.MethodPut, "/me/player/play", nil, body)
}

var linkRE = regexp.MustCompile(`open\.spotify\.com/(?:intl-[a-z-]+/)?(track|album|artist|playlist|show|episode|audiobook)/([A-Za-z0-9]+)`)
var uriRE = regexp.MustCompile(`^spotify:(?:user:[^:]+:)?(track|album|artist|playlist|show|episode|audiobook):([A-Za-z0-9]+)$`)

// toURI turns a Spotify link or URI into a URI, or returns "" for plain text.
func toURI(s string) string {
	s = strings.TrimSpace(s)
	if m := linkRE.FindStringSubmatch(s); m != nil {
		return "spotify:" + m[1] + ":" + m[2]
	}
	if m := uriRE.FindStringSubmatch(s); m != nil {
		return "spotify:" + m[1] + ":" + m[2]
	}
	return ""
}

func uriKind(uri string) string {
	if m := uriRE.FindStringSubmatch(uri); m != nil {
		return m[1]
	}
	return ""
}

func (c *Client) userID(ctx context.Context) (string, error) {
	c.mu.Lock()
	id := c.tok.UserID
	c.mu.Unlock()
	if id != "" {
		return id, nil
	}
	var me struct {
		ID string `json:"id"`
	}
	if err := c.do(ctx, http.MethodGet, "/me", nil, nil, &me); err != nil {
		return "", err
	}
	c.mu.Lock()
	c.tok.UserID = me.ID
	_ = saveToken(c.cfg, c.tok)
	c.mu.Unlock()
	return me.ID, nil
}

func (c *Client) cmdLiked(ctx context.Context, out io.Writer) error {
	uid, err := c.userID(ctx)
	if err != nil {
		return err
	}
	err = c.playerCmd(ctx, http.MethodPut, "/me/player/play", nil,
		map[string]any{"context_uri": "spotify:user:" + uid + ":collection"})
	if err != nil && !errors.Is(err, errNoDevice) && isStatus(err, 400, 403, 404) {
		// Fall back to sending your most recent 50 liked songs as a list.
		var r struct {
			Items []struct {
				Track *Item `json:"track"`
			} `json:"items"`
		}
		if lerr := c.do(ctx, http.MethodGet, "/me/tracks", url.Values{"limit": {"50"}}, nil, &r); lerr != nil {
			return err
		}
		var uris []string
		for _, x := range r.Items {
			if x.Track != nil && x.Track.URI != "" {
				uris = append(uris, x.Track.URI)
			}
		}
		if len(uris) == 0 {
			return errors.New("you don't have any Liked Songs yet")
		}
		err = c.playerCmd(ctx, http.MethodPut, "/me/player/play", nil, map[string]any{"uris": uris})
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Playing your Liked Songs.")
	return nil
}

func (c *Client) cmdQueue(ctx context.Context, out io.Writer) error {
	var r struct {
		CurrentlyPlaying *Item   `json:"currently_playing"`
		Queue            []*Item `json:"queue"`
	}
	if err := c.do(ctx, http.MethodGet, "/me/player/queue", nil, nil, &r); err != nil {
		return err
	}
	if r.CurrentlyPlaying != nil {
		fmt.Fprintf(out, "Now playing %s.\n", r.CurrentlyPlaying.Describe())
	}
	if len(r.Queue) == 0 {
		fmt.Fprintln(out, "Nothing is queued.")
		return nil
	}
	if len(r.Queue) > 10 {
		r.Queue = r.Queue[:10]
	}
	return printList(out, "Up next:", r.Queue, false)
}

func (c *Client) cmdSearch(ctx context.Context, rest []string, out io.Writer) error {
	typ, limit := "track", 5
	var words []string
	for i := 0; i < len(rest); i++ {
		switch a := rest[i]; {
		case (a == "--type" || a == "-t") && i+1 < len(rest):
			typ = strings.ToLower(rest[i+1])
			i++
		case strings.HasPrefix(a, "--type="):
			typ = strings.ToLower(strings.TrimPrefix(a, "--type="))
		case (a == "--limit" || a == "-n") && i+1 < len(rest):
			limit, _ = strconv.Atoi(rest[i+1])
			i++
		default:
			words = append(words, a)
		}
	}
	aliases := map[string]string{
		"song": "track", "songs": "track", "tracks": "track", "artists": "artist", "albums": "album",
		"playlists": "playlist", "podcast": "show", "podcasts": "show", "shows": "show",
		"episodes": "episode", "book": "audiobook", "books": "audiobook", "audiobooks": "audiobook",
	}
	if a, ok := aliases[typ]; ok {
		typ = a
	}
	switch typ {
	case "track", "artist", "album", "playlist", "show", "episode", "audiobook":
	default:
		return fmt.Errorf("search type must be track, artist, album, playlist, show, episode or audiobook, not %q", typ)
	}
	query := strings.TrimSpace(strings.Join(words, " "))
	if query == "" {
		return errors.New("say what to search for, e.g. `spot search --type artist taylor`")
	}
	items, err := c.search(ctx, query, typ, limit)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Fprintf(out, "No results for %q.\n", query)
		return nil
	}
	return printList(out, fmt.Sprintf("Results for %q (play one with `spot play <uri>`):", query), items, true)
}

func printList(out io.Writer, title string, items []*Item, withURI bool) error {
	fmt.Fprintln(out, title)
	n := 0
	for _, it := range items {
		if it == nil {
			continue
		}
		n++
		if withURI {
			fmt.Fprintf(out, "%d. %s  %s\n", n, it.Describe(), it.URI)
		} else {
			fmt.Fprintf(out, "%d. %s\n", n, it.Describe())
		}
	}
	if n == 0 {
		fmt.Fprintln(out, "(none)")
	}
	return nil
}

// --- library and playlists ---

// currentOrSearch returns the named song, or the one playing now.
func (c *Client) currentOrSearch(ctx context.Context, query string) (*Item, error) {
	if query != "" {
		if uri := toURI(query); uri != "" {
			return &Item{URI: uri, Name: uri, Type: uriKind(uri)}, nil
		}
		return c.searchOne(ctx, query, "track")
	}
	s, err := c.state(ctx)
	if err != nil {
		return nil, err
	}
	if s == nil || s.Item == nil {
		return nil, errors.New("nothing is playing, so say which song")
	}
	return s.Item, nil
}

func (c *Client) cmdLike(ctx context.Context, like bool, query string, out io.Writer) error {
	it, err := c.currentOrSearch(ctx, query)
	if err != nil {
		return err
	}
	method := http.MethodPut
	if !like {
		method = http.MethodDelete
	}
	// Current endpoint (2026): /me/library?uris=...; older apps used /me/tracks?ids=...
	err = c.do(ctx, method, "/me/library", url.Values{"uris": {it.URI}}, nil, nil)
	if isStatus(err, 404, 405) && it.Type == "track" {
		id := it.ID
		if id == "" {
			id = it.URI[strings.LastIndex(it.URI, ":")+1:]
		}
		err = c.do(ctx, method, "/me/tracks", url.Values{"ids": {id}}, nil, nil)
	}
	if err != nil {
		return err
	}
	if like {
		fmt.Fprintf(out, "Added %s to your Liked Songs.\n", it.Describe())
	} else {
		fmt.Fprintf(out, "Removed %s from your Liked Songs.\n", it.Describe())
	}
	return nil
}

func (c *Client) myPlaylists(ctx context.Context) ([]*Item, error) {
	var all []*Item
	for offset := 0; offset < 500; offset += 50 {
		var r struct {
			Items []*Item `json:"items"`
			Next  *string `json:"next"`
		}
		q := url.Values{"limit": {"50"}, "offset": {strconv.Itoa(offset)}}
		if err := c.do(ctx, http.MethodGet, "/me/playlists", q, nil, &r); err != nil {
			return nil, err
		}
		for _, it := range r.Items {
			if it != nil && it.URI != "" {
				all = append(all, it)
			}
		}
		if r.Next == nil || *r.Next == "" || len(r.Items) == 0 {
			break
		}
	}
	return all, nil
}

func normalize(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer("’", "'", "&", "and").Replace(s)
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return !(r == '\'' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127)
	}), " ")
}

// matchPlaylist finds a playlist by name: exact, then prefix, then contains,
// then "all the words appear".
func matchPlaylist(pls []*Item, name string) *Item {
	want := normalize(name)
	if want == "" {
		return nil
	}
	tests := []func(string) bool{
		func(n string) bool { return n == want },
		func(n string) bool { return strings.HasPrefix(n, want) },
		func(n string) bool { return strings.Contains(n, want) },
		func(n string) bool {
			for _, w := range strings.Fields(want) {
				if !strings.Contains(n, w) {
					return false
				}
			}
			return true
		},
	}
	for _, t := range tests {
		for _, p := range pls {
			if t(normalize(p.Name)) {
				return p
			}
		}
	}
	return nil
}

// shortcutName normalizes a playlist shortcut name: "My Discover-Weekly
// playlist" and DISCOVER_WEEKLY both become "discover weekly".
func shortcutName(s string) string {
	s = strings.ToLower(strings.NewReplacer("_", " ", "-", " ").Replace(s))
	s = strings.Join(strings.Fields(s), " ")
	for _, p := range []string{"my ", "the "} {
		s = strings.TrimPrefix(s, p)
	}
	return strings.TrimSuffix(s, " playlist")
}

// shortcut finds a playlist named in the config (PLAYLIST_<NAME>=<link>).
func (c *Client) shortcut(name string) *Item {
	if uri := c.cfg.Playlists[shortcutName(name)]; uri != "" {
		return &Item{URI: uri, Name: titleCase(shortcutName(name)), Type: "playlist"}
	}
	return nil
}

// findPlaylist looks at your named shortcuts, then your own playlists, then
// searches Spotify.
func (c *Client) findPlaylist(ctx context.Context, name string) (*Item, error) {
	if uri := toURI(name); uri != "" {
		return &Item{URI: uri, Name: uri}, nil
	}
	if p := c.shortcut(name); p != nil {
		return p, nil
	}
	pls, err := c.myPlaylists(ctx)
	if err != nil {
		return nil, err
	}
	if p := matchPlaylist(pls, name); p != nil {
		return p, nil
	}
	return c.searchOne(ctx, name, "playlist")
}

func (c *Client) createPlaylist(ctx context.Context, name string) (*Item, error) {
	body := map[string]any{"name": name, "public": false, "description": "Made with spot"}
	var pl Item
	err := c.do(ctx, http.MethodPost, "/me/playlists", nil, body, &pl)
	if isStatus(err, 404, 405) { // older endpoint
		uid, uerr := c.userID(ctx)
		if uerr != nil {
			return nil, uerr
		}
		err = c.do(ctx, http.MethodPost, "/users/"+url.PathEscape(uid)+"/playlists", nil, body, &pl)
	}
	if err != nil {
		return nil, err
	}
	if pl.Name == "" {
		pl.Name = name
	}
	return &pl, nil
}

// cmdPlaylistEdit handles "addto" and "removefrom":
//
//	spot addto "Road Trip"              (current song)
//	spot addto "Road Trip" "hey jude"   (a named song)
//	spot addto Road Trip -- hey jude    (unquoted, split by --)
func (c *Client) cmdPlaylistEdit(ctx context.Context, add bool, rest []string, out io.Writer) error {
	if len(rest) == 0 {
		return errors.New("say which playlist, e.g. `spot addto \"Road Trip\"`")
	}
	pls, err := c.myPlaylists(ctx)
	if err != nil {
		return err
	}
	var plName, song string
	if i := indexOf(rest, "--"); i >= 0 {
		plName, song = strings.Join(rest[:i], " "), strings.Join(rest[i+1:], " ")
	} else if matchPlaylist(pls, strings.Join(rest, " ")) != nil {
		plName = strings.Join(rest, " ")
	} else {
		plName, song = rest[0], strings.Join(rest[1:], " ")
	}
	pl := matchPlaylist(pls, plName)
	if pl == nil {
		return fmt.Errorf("you don't have a playlist called %q (only your own playlists can be changed)", plName)
	}
	it, err := c.currentOrSearch(ctx, strings.TrimSpace(song))
	if err != nil {
		return err
	}
	id := url.PathEscape(pl.ID)
	if add {
		body := map[string]any{"uris": []string{it.URI}}
		err = c.do(ctx, http.MethodPost, "/playlists/"+id+"/items", nil, body, nil)
		if isStatus(err, 404, 405) {
			err = c.do(ctx, http.MethodPost, "/playlists/"+id+"/tracks", nil, body, nil)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Added %s to %q.\n", it.Describe(), pl.Name)
		return nil
	}
	// The remove call changed in 2026; try the current form, then the older ones.
	entry := []map[string]string{{"uri": it.URI}}
	variants := []struct {
		path string
		body map[string]any
	}{
		{"/items", map[string]any{"items": entry}},
		{"/items", map[string]any{"tracks": entry}},
		{"/tracks", map[string]any{"tracks": entry}},
	}
	for _, v := range variants {
		err = c.do(ctx, http.MethodDelete, "/playlists/"+id+v.path, nil, v.body, nil)
		if !isStatus(err, 400, 404, 405) {
			break
		}
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Removed %s from %q.\n", it.Describe(), pl.Name)
	return nil
}

func indexOf(xs []string, s string) int {
	for i, x := range xs {
		if x == s {
			return i
		}
	}
	return -1
}
