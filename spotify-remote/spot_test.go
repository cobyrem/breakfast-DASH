package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeSpotify stands in for api.spotify.com and accounts.spotify.com.
type call struct {
	Method, Path, Query, Auth string
	Body                      map[string]any
}

type fakeSpotify struct {
	t        *testing.T
	calls    []call
	handlers map[string]func(w http.ResponseWriter, r *http.Request, body map[string]any)
}

func (f *fakeSpotify) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.calls = append(f.calls, call{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), body})
	if h, ok := f.handlers[r.Method+" "+r.URL.Path]; ok {
		h(w, r, body)
		return
	}
	f.t.Errorf("unexpected request %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
	w.WriteHeader(500)
}

func (f *fakeSpotify) on(route string, h func(w http.ResponseWriter, r *http.Request, body map[string]any)) {
	f.handlers[route] = h
}

func (f *fakeSpotify) find(method, path string) []call {
	var out []call
	for _, c := range f.calls {
		if c.Method == method && c.Path == path {
			out = append(out, c)
		}
	}
	return out
}

func jsonReply(status int, v any) func(http.ResponseWriter, *http.Request, map[string]any) {
	return func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if v != nil {
			json.NewEncoder(w).Encode(v)
		}
	}
}

func noContent(w http.ResponseWriter, r *http.Request, _ map[string]any) { w.WriteHeader(204) }

func spotifyErr(status int, msg, reason string) func(http.ResponseWriter, *http.Request, map[string]any) {
	return jsonReply(status, map[string]any{"error": map[string]any{"status": status, "message": msg, "reason": reason}})
}

func setup(t *testing.T) (*fakeSpotify, *Client) {
	t.Helper()
	f := &fakeSpotify{t: t, handlers: map[string]func(http.ResponseWriter, *http.Request, map[string]any){}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	oldAPI, oldAcc := apiBase, accountsBase
	apiBase, accountsBase = srv.URL+"/v1", srv.URL
	t.Cleanup(func() { apiBase, accountsBase = oldAPI, oldAcc })
	cfg := Config{ClientID: "cid", Dir: t.TempDir()}
	tok := &Token{AccessToken: "tok", RefreshToken: "r1", ExpiresAt: time.Now().Add(time.Hour), UserID: "me"}
	return f, &Client{cfg: cfg, hc: srv.Client(), tok: tok}
}

func run(t *testing.T, c *Client, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := c.run(context.Background(), args, &out)
	return strings.TrimSpace(out.String()), err
}

func TestRefreshesTokenAndFindsPhoneWhenNothingIsActive(t *testing.T) {
	f, c := setup(t)
	c.tok.ExpiresAt = time.Now().Add(-time.Minute) // expired
	f.on("POST /api/token", func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "r1" || r.Form.Get("client_id") != "cid" {
			t.Errorf("bad refresh form: %v", r.Form)
		}
		jsonReply(200, map[string]any{"access_token": "new", "refresh_token": "r2", "expires_in": 3600})(w, r, nil)
	})
	f.on("PUT /v1/me/player/play", func(w http.ResponseWriter, r *http.Request, b map[string]any) {
		if r.URL.Query().Get("device_id") == "phone1" {
			noContent(w, r, b)
			return
		}
		spotifyErr(404, "Player command failed: No active device found", "NO_ACTIVE_DEVICE")(w, r, b)
	})
	f.on("GET /v1/me/player/devices", jsonReply(200, map[string]any{"devices": []map[string]any{
		{"id": "pc1", "name": "Laptop", "type": "Computer"},
		{"id": "phone1", "name": "Coby's iPhone", "type": "Smartphone"},
	}}))

	out, err := run(t, c, "play")
	if err != nil || out != "Playing." {
		t.Fatalf("got %q, %v", out, err)
	}
	plays := f.find("PUT", "/v1/me/player/play")
	if len(plays) != 2 || plays[1].Query != "device_id=phone1" || plays[1].Auth != "Bearer new" {
		t.Fatalf("plays = %+v", plays)
	}
	saved, err := loadToken(c.cfg)
	if err != nil || saved.AccessToken != "new" || saved.RefreshToken != "r2" {
		t.Fatalf("saved token = %+v, %v", saved, err)
	}
	if fi, _ := os.Stat(tokenPath(c.cfg)); fi.Mode().Perm() != 0o600 {
		t.Errorf("token file mode = %v", fi.Mode().Perm())
	}
}

func TestRetriesOnceWhenTokenRejected(t *testing.T) {
	f, c := setup(t)
	f.on("POST /api/token", jsonReply(200, map[string]any{"access_token": "fresh", "expires_in": 3600}))
	f.on("POST /v1/me/player/next", func(w http.ResponseWriter, r *http.Request, b map[string]any) {
		if r.Header.Get("Authorization") == "Bearer fresh" {
			noContent(w, r, b)
			return
		}
		spotifyErr(401, "The access token expired", "")(w, r, b)
	})
	if _, err := run(t, c, "next"); err != nil {
		t.Fatal(err)
	}
	if c.tok.RefreshToken != "r1" {
		t.Errorf("refresh token should be kept when Spotify doesn't send a new one, got %q", c.tok.RefreshToken)
	}
}

func TestSongPlaysTopResultInsideItsAlbum(t *testing.T) {
	f, c := setup(t)
	f.on("GET /v1/search", func(w http.ResponseWriter, r *http.Request, b map[string]any) {
		q := r.URL.Query()
		if q.Get("q") != "hey jude" || q.Get("type") != "track" || q.Get("limit") != "1" {
			t.Errorf("search query = %v", q)
		}
		jsonReply(200, map[string]any{"tracks": map[string]any{"items": []any{nil, map[string]any{
			"name": "Hey Jude", "uri": "spotify:track:T1", "type": "track",
			"artists": []map[string]any{{"name": "The Beatles"}},
			"album":   map[string]any{"name": "1", "uri": "spotify:album:A1", "type": "album"},
		}}}})(w, r, b)
	})
	f.on("PUT /v1/me/player/play", noContent)

	out, err := run(t, c, "song", "hey", "jude")
	if err != nil || out != `Playing "Hey Jude" by The Beatles.` {
		t.Fatalf("got %q, %v", out, err)
	}
	body := f.find("PUT", "/v1/me/player/play")[0].Body
	want := map[string]any{"context_uri": "spotify:album:A1", "offset": map[string]any{"uri": "spotify:track:T1"}}
	if !reflect.DeepEqual(body, want) {
		t.Fatalf("play body = %v", body)
	}
}

// market=from_token needs the user-read-private scope, which spot doesn't ask
// for: Spotify answers 403 "Insufficient client scope". Without a market,
// Spotify uses the signed-in user's country anyway.
func TestSearchesDoNotSendMarketFromToken(t *testing.T) {
	f, c := setup(t)
	f.on("GET /v1/search", jsonReply(200, map[string]any{}))
	for _, args := range [][]string{{"song", "x"}, {"play", "x"}, {"some", "x"}, {"search", "x"}} {
		run(t, c, args...) // no results is fine; only the query matters here
	}
	searches := f.find("GET", "/v1/search")
	if len(searches) < 4 {
		t.Fatalf("expected a search per command, got %d", len(searches))
	}
	for _, s := range searches {
		if strings.Contains(s.Query, "market=") {
			t.Errorf("search sent a market: %s", s.Query)
		}
	}
}

func TestDJPlaysTheDJPlaylist(t *testing.T) {
	f, c := setup(t)
	f.on("PUT /v1/me/player/play", noContent)
	out, err := run(t, c, "dj")
	if err != nil {
		t.Fatal(err)
	}
	plays := f.find("PUT", "/v1/me/player/play")
	if len(plays) != 1 || plays[0].Body["context_uri"] != "spotify:playlist:37i9dQZF1EYkqdzj48dyYq" {
		t.Fatalf("plays = %+v", plays)
	}
	if !strings.Contains(out, "DJ") {
		t.Errorf("reply = %q", out)
	}
}

func TestPlaylistShortcutsFromConfig(t *testing.T) {
	f, c := setup(t)
	f.on("PUT /v1/me/player/play", noContent)
	c.cfg.Playlists = map[string]string{"discover weekly": "spotify:playlist:DW1"}
	for _, args := range [][]string{
		{"play", "discover weekly"},
		{"play", "my discover weekly"},
		{"playlist", "discover weekly"},
		{"playlist", "Discover Weekly playlist"},
		{"say", "play my discover weekly playlist"},
	} {
		if _, err := run(t, c, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	for i, p := range f.find("PUT", "/v1/me/player/play") {
		if p.Body["context_uri"] != "spotify:playlist:DW1" {
			t.Errorf("play %d: %v", i, p.Body)
		}
	}
	if n := len(f.find("PUT", "/v1/me/player/play")); n != 5 {
		t.Errorf("plays = %d, want 5", n)
	}
	if len(f.find("GET", "/v1/search"))+len(f.find("GET", "/v1/me/playlists")) != 0 {
		t.Error("a shortcut shouldn't search")
	}
}

func TestConfigReadsPlaylistShortcuts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SPOT_CONFIG_DIR", dir)
	os.WriteFile(filepath.Join(dir, "config"), []byte("PLAYLIST_DISCOVER_WEEKLY=https://open.spotify.com/playlist/DW1?si=abc\nPLAYLIST_BAD=not a link\n"), 0o600)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Playlists, map[string]string{"discover weekly": "spotify:playlist:DW1"}) {
		t.Errorf("playlists = %v", cfg.Playlists)
	}
}

func TestPlaylistPrefersYourOwn(t *testing.T) {
	f, c := setup(t)
	f.on("GET /v1/me/playlists", jsonReply(200, map[string]any{"items": []map[string]any{
		{"name": "Chill", "uri": "spotify:playlist:P0", "id": "P0", "type": "playlist"},
		{"name": "Road Trip 2024", "uri": "spotify:playlist:P1", "id": "P1", "type": "playlist", "owner": map[string]any{"display_name": "Coby"}},
	}, "next": nil}))
	f.on("PUT /v1/me/player/play", noContent)

	out, err := run(t, c, "playlist", "road", "trip")
	if err != nil || out != `Playing "Road Trip 2024" (playlist by Coby).` {
		t.Fatalf("got %q, %v", out, err)
	}
	if got := f.find("PUT", "/v1/me/player/play")[0].Body["context_uri"]; got != "spotify:playlist:P1" {
		t.Fatalf("context_uri = %v", got)
	}
	if len(f.find("GET", "/v1/search")) != 0 {
		t.Error("should not search when your own playlist matches")
	}
}

func myPlaylistsAndNowPlaying(f *fakeSpotify) {
	f.on("GET /v1/me/playlists", jsonReply(200, map[string]any{"items": []map[string]any{
		{"name": "Road Trip", "uri": "spotify:playlist:P1", "id": "P1", "type": "playlist"},
	}}))
	f.on("GET /v1/me/player", jsonReply(200, map[string]any{
		"is_playing": true, "device": map[string]any{"id": "phone1", "name": "iPhone"},
		"item": map[string]any{"name": "Song", "uri": "spotify:track:T9", "id": "T9", "type": "track"},
	}))
}

func TestAddToPlaylistUnquotedName(t *testing.T) {
	f, c := setup(t)
	myPlaylistsAndNowPlaying(f)
	f.on("POST /v1/playlists/P1/items", jsonReply(201, map[string]any{"snapshot_id": "s"}))

	out, err := run(t, c, "addto", "Road", "Trip") // whole text matches a playlist -> current song
	if err != nil || out != `Added "Song" to "Road Trip".` {
		t.Fatalf("got %q, %v", out, err)
	}
	if got := f.find("POST", "/v1/playlists/P1/items")[0].Body["uris"]; !reflect.DeepEqual(got, []any{"spotify:track:T9"}) {
		t.Fatalf("uris = %v", got)
	}
}

func TestRemoveFromPlaylistFallsBackToOlderForm(t *testing.T) {
	f, c := setup(t)
	myPlaylistsAndNowPlaying(f)
	f.on("DELETE /v1/playlists/P1/items", func(w http.ResponseWriter, r *http.Request, b map[string]any) {
		if _, ok := b["tracks"]; ok {
			jsonReply(200, map[string]any{"snapshot_id": "s"})(w, r, b)
			return
		}
		spotifyErr(400, "Missing tracks", "")(w, r, b)
	})
	out, err := run(t, c, "removefrom", "road trip")
	if err != nil || out != `Removed "Song" from "Road Trip".` {
		t.Fatalf("got %q, %v", out, err)
	}
	if n := len(f.find("DELETE", "/v1/playlists/P1/items")); n != 2 {
		t.Fatalf("expected 2 attempts, got %d", n)
	}
}

func TestLikeUsesLibraryEndpoint(t *testing.T) {
	f, c := setup(t)
	myPlaylistsAndNowPlaying(f)
	f.on("PUT /v1/me/library", noContent)
	if _, err := run(t, c, "like"); err != nil {
		t.Fatal(err)
	}
	if q := f.find("PUT", "/v1/me/library")[0].Query; q != "uris=spotify%3Atrack%3AT9" {
		t.Fatalf("query = %s", q)
	}
}

func TestLikedSongsFallsBackToTrackList(t *testing.T) {
	f, c := setup(t)
	f.on("PUT /v1/me/player/play", func(w http.ResponseWriter, r *http.Request, b map[string]any) {
		if b["context_uri"] != nil {
			spotifyErr(400, "Invalid context uri", "")(w, r, b)
			return
		}
		noContent(w, r, b)
	})
	f.on("GET /v1/me/tracks", jsonReply(200, map[string]any{"items": []map[string]any{
		{"track": map[string]any{"uri": "spotify:track:L1"}}, {"track": map[string]any{"uri": "spotify:track:L2"}},
	}}))
	out, err := run(t, c, "liked")
	if err != nil || out != "Playing your Liked Songs." {
		t.Fatalf("got %q, %v", out, err)
	}
	plays := f.find("PUT", "/v1/me/player/play")
	if plays[0].Body["context_uri"] != "spotify:user:me:collection" || !reflect.DeepEqual(plays[len(plays)-1].Body["uris"], []any{"spotify:track:L1", "spotify:track:L2"}) {
		t.Fatalf("plays = %+v", plays)
	}
}

func TestPauseWhenAlreadyPaused(t *testing.T) {
	f, c := setup(t)
	f.on("PUT /v1/me/player/pause", spotifyErr(403, "Player command failed: Restriction violated", "UNKNOWN"))
	out, err := run(t, c, "pause")
	if err != nil || out != "Already paused." {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestVolumeOnPhoneThatDoesNotAllowIt(t *testing.T) {
	f, c := setup(t)
	f.on("GET /v1/me/player", jsonReply(200, map[string]any{"device": map[string]any{"name": "iPhone", "supports_volume": false}}))
	_, err := run(t, c, "volume", "up")
	if err == nil || !strings.Contains(err.Error(), "volume buttons") {
		t.Fatalf("err = %v", err)
	}
}

func TestShuffleAndRepeat(t *testing.T) {
	f, c := setup(t)
	f.on("GET /v1/me/player", jsonReply(200, map[string]any{"shuffle_state": false, "repeat_state": "context", "device": map[string]any{"name": "iPhone"}}))
	f.on("PUT /v1/me/player/shuffle", noContent)
	f.on("PUT /v1/me/player/repeat", noContent)
	if out, _ := run(t, c, "shuffle"); out != "Shuffle on." {
		t.Errorf("shuffle toggle: %q", out)
	}
	if out, _ := run(t, c, "repeat"); out != "Repeat this song." {
		t.Errorf("repeat cycle: %q", out)
	}
	if out, _ := run(t, c, "repeat", "all"); out != "Repeat the playlist/album." {
		t.Errorf("repeat all: %q", out)
	}
	if q := f.find("PUT", "/v1/me/player/repeat")[1].Query; q != "state=context" {
		t.Errorf("repeat all query = %s", q)
	}
}

func TestNoDevicesGivesHelpfulMessage(t *testing.T) {
	f, c := setup(t)
	f.on("POST /v1/me/player/next", spotifyErr(404, "Player command failed: No active device found", "NO_ACTIVE_DEVICE"))
	f.on("GET /v1/me/player/devices", jsonReply(200, map[string]any{"devices": []any{}}))
	_, err := run(t, c, "next")
	if err == nil || !strings.Contains(err.Error(), "Open the Spotify app on your iPhone") {
		t.Fatalf("err = %v", err)
	}
}

func TestServeRequiresTokenAndRunsCommands(t *testing.T) {
	f, c := setup(t)
	f.on("POST /v1/me/player/next", noContent)
	h := serveMux(c, "s3cret")

	post := func(auth, body string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "/run", strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var r map[string]any
		json.Unmarshal(rec.Body.Bytes(), &r)
		return rec.Code, r
	}
	if code, _ := post("wrong", `{"args":["next"]}`); code != 401 {
		t.Errorf("wrong token: %d", code)
	}
	if code, r := post("s3cret", `{"command":"spot next"}`); code != 200 || r["text"] != "Skipped to the next track." {
		t.Errorf("next: %d %v", code, r)
	}
	if code, _ := post("s3cret", `{"args":["login"]}`); code != 400 {
		t.Errorf("login over HTTP should be refused: %d", code)
	}
}

func TestToURI(t *testing.T) {
	cases := map[string]string{
		"https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC?si=abc":     "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
		"https://open.spotify.com/intl-de/playlist/37i9dQZF1DXcBWIGoYBM5M": "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M",
		"spotify:album:1A2B3C":        "spotify:album:1A2B3C",
		"spotify:user:bob:playlist:X": "spotify:playlist:X",
		"hey jude":                    "",
	}
	for in, want := range cases {
		if got := toURI(in); got != want {
			t.Errorf("toURI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitArgs(t *testing.T) {
	got := splitArgs(`addto "Road Trip" don't stop believin'`)
	want := []string{"addto", "Road Trip", "don't", "stop", "believin'"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestChooseDevice(t *testing.T) {
	devs := []Device{
		{ID: "a", Name: "Kitchen", Type: "Speaker"},
		{ID: "b", Name: "Restricted", Type: "Smartphone", IsRestricted: true},
		{ID: "c", Name: "Coby's iPhone", Type: "Smartphone"},
	}
	if d, _ := chooseDevice(devs, ""); d.ID != "c" {
		t.Errorf("default should pick the phone, got %s", d.ID)
	}
	if d, _ := chooseDevice(devs, "kitchen"); d.ID != "a" {
		t.Errorf("named device, got %s", d.ID)
	}
	if _, err := chooseDevice(nil, ""); err != errNoDevice {
		t.Errorf("no devices: %v", err)
	}
}

func TestConfigFileAndEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SPOT_CONFIG_DIR", dir)
	t.Setenv("SPOTIFY_CLIENT_ID", "")
	t.Setenv("SPOTIFY_DEVICE", "")
	if err := saveConfigValue(dir, "SPOTIFY_CLIENT_ID", "abc"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfigValue(dir, "SPOTIFY_CLIENT_ID", "xyz"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "config"), append(mustRead(t, filepath.Join(dir, "config")), []byte("SPOTIFY_DEVICE=\"iPhone\"\n")...), 0o600)
	cfg, err := loadConfig()
	if err != nil || cfg.ClientID != "xyz" || cfg.Device != "iPhone" {
		t.Fatalf("cfg = %+v, %v", cfg, err)
	}
	t.Setenv("SPOTIFY_DEVICE", "Car")
	if cfg, _ := loadConfig(); cfg.Device != "Car" {
		t.Errorf("env should override file, got %q", cfg.Device)
	}
}

func mustRead(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLoginByPastingTheAddress(t *testing.T) {
	f, c := setup(t)
	f.on("POST /api/token", func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		r.ParseForm()
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "CODE123" || r.Form.Get("code_verifier") == "" {
			t.Errorf("bad code exchange: %v", r.Form)
		}
		jsonReply(200, map[string]any{"access_token": "a1", "refresh_token": "r1", "expires_in": 3600})(w, r, nil)
	})
	f.on("GET /v1/me", jsonReply(200, map[string]any{"id": "user42", "display_name": "Coby"}))

	cfg := c.cfg
	cfg.ClientID = ""
	cfg.RedirectURI = "http://127.0.0.1:0/callback" // port 0: listener can't be reached, forcing the paste path
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- runLogin(cfg, []string{"my-client-id"}, inR, outW); outW.Close() }()

	// Read the printed link, pull out its state, and "paste" the callback address.
	buf := make([]byte, 64<<10)
	var printed string
	for !strings.Contains(printed, "press Enter") {
		n, err := outR.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		printed += string(buf[:n])
	}
	i := strings.Index(printed, "state=")
	state := printed[i+6:]
	state = state[:strings.IndexAny(state, "&\n")]
	go io.Copy(io.Discard, outR)
	io.WriteString(inW, "not a url\n")
	io.WriteString(inW, "http://127.0.0.1:8888/callback?code=CODE123&state="+state+"\n")

	if err := <-done; err != nil {
		t.Fatal(err)
	}
	tok, err := loadToken(cfg)
	if err != nil || tok.RefreshToken != "r1" || tok.UserID != "user42" {
		t.Fatalf("token = %+v, %v", tok, err)
	}
	file, _ := readConfigFile(filepath.Join(cfg.Dir, "config"))
	if file["SPOTIFY_CLIENT_ID"] != "my-client-id" {
		t.Errorf("client id not saved: %v", file)
	}
	if !strings.Contains(printed, "code_challenge_method=S256") || !strings.Contains(printed, "user-modify-playback-state") {
		t.Errorf("auth link missing PKCE or scopes:\n%s", printed)
	}
}
