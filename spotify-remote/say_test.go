package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestParseRequest(t *testing.T) {
	cases := map[string][][]string{
		// Everyday phrasings
		"throw on some lofi":                 {{"some", "lofi"}},
		"play something chill":               {{"some", "chill"}},
		"play songs by drake":                {{"artist", "drake"}},
		"i want to hear bohemian rhapsody":   {{"play", "bohemian rhapsody"}},
		"skip this, it sucks":                {{"next"}},
		"turn it down a bit":                 {{"volume", "down"}},
		"play thank u, next":                 {{"play", "thank u, next"}},
		"play the next episode of the daily": {{"podcast", "the daily"}},
		"what's this song called":            {{"status"}},
		"can you play the new sza album":     {{"album", "sza"}},
		"play kendrick":                      {{"play", "kendrick"}},
		// The request from the chat
		"Play some Kendrick Lamar. Turn repeat off and skip to the next song. What's playing? Add it to my gym playlist, then queue up Levitating.": {
			{"some", "kendrick lamar"}, {"repeat", "off"}, {"next"}, {"status"}, {"addto", "gym", "--"}, {"add", "levitating"},
		},
		"Play my liked songs on shuffle. Skip this one. What's playing? Like it, then queue up Mr. Brightside.": {
			{"shuffle", "on"}, {"liked"}, {"next"}, {"status"}, {"like"}, {"add", "mr brightside"},
		},
		// Basics
		"pause":                     {{"pause"}},
		"stop the music":            {{"pause"}},
		"Hey Grok, resume please":   {{"play"}},
		"play":                      {{"play"}},
		"skip":                      {{"next"}},
		"next song":                 {{"next"}},
		"skip this song":            {{"next"}},
		"skip twice":                {{"next"}, {"next"}},
		"skip 3 songs":              {{"next"}, {"next"}, {"next"}},
		"go back":                   {{"prev"}},
		"play the last song again":  {{"prev"}},
		"what's playing":            {{"status"}},
		"what song is this?":        {{"status"}},
		"who sings this":            {{"status"}},
		"what's next":               {{"queue"}},
		"what did i just listen to": {{"recent"}},
		// Modes and volume
		"shuffle on":            {{"shuffle", "on"}},
		"turn off shuffle":      {{"shuffle", "off"}},
		"shuffle":               {{"shuffle"}},
		"repeat this song":      {{"repeat", "track"}},
		"turn repeat off":       {{"repeat", "off"}},
		"repeat the playlist":   {{"repeat", "all"}},
		"turn it up":            {{"volume", "up"}},
		"quieter":               {{"volume", "down"}},
		"set the volume to 40%": {{"volume", "40"}},
		// Playing things
		"play kendrick lamar":                    {{"play", "kendrick lamar"}},
		"play some drake":                        {{"some", "drake"}},
		"play humble by kendrick lamar":          {{"songby", "humble", "kendrick lamar"}},
		"play the song hey jude":                 {{"song", "hey jude"}},
		"play my road trip playlist":             {{"playlist", "road trip"}},
		"play the playlist chill vibes":          {{"playlist", "chill vibes"}},
		"put on the album rumours":               {{"album", "rumours"}},
		"play the latest episode of joe rogan":   {{"podcast", "joe rogan"}},
		"play the huberman lab podcast":          {{"podcast", "the huberman lab"}},
		"play the audiobook project hail mary":   {{"audiobook", "project hail mary"}},
		"play my liked songs":                    {{"liked"}},
		"play dj":                                {{"dj"}},
		"dj":                                     {{"dj"}},
		"play my dj":                             {{"dj"}},
		"start the ai dj":                        {{"dj"}},
		"put on spotify dj":                      {{"dj"}},
		"play dj snake":                          {{"play", "dj snake"}},
		"shuffle my gym playlist":                {{"shuffle", "on"}, {"playlist", "gym"}},
		"play simon and garfunkel":               {{"play", "simon and garfunkel"}},
		"play don't stop believin'":              {{"play", "don't stop believin"}},
		"play hey jude on spotify":               {{"play", "hey jude"}},
		"https://open.spotify.com/album/A1?si=x": {{"play", "spotify:album:A1"}},
		// Library and queue
		"like this song":                       {{"like"}},
		"add this to my liked songs":           {{"like"}},
		"unlike it":                            {{"unlike"}},
		"add this to gym":                      {{"addto", "gym", "--"}},
		"add levitating to my gym playlist":    {{"addto", "gym", "--", "levitating"}},
		"remove this from my gym playlist":     {{"removefrom", "gym", "--"}},
		"queue up levitating":                  {{"add", "levitating"}},
		"add levitating to the queue":          {{"add", "levitating"}},
		"play blinding lights next":            {{"add", "blinding lights"}},
		"make a playlist called summer drives": {{"newplaylist", "Summer Drives"}},
		"list my playlists":                    {{"playlists"}},
		// Devices
		"move it to the kitchen speaker":                                {{"transfer", "kitchen"}},
		"play it on my laptop":                                          {{"transfer", "laptop"}},
		"what devices are there":                                        {{"devices"}},
		"play https://open.spotify.com/playlist/AbC123?si=x, then skip": {{"play", "spotify:playlist:AbC123"}, {"next"}},
		"now playing":                                                   {{"status"}},
		"shuffle play my road trip playlist":                            {{"shuffle", "on"}, {"playlist", "road trip"}},
	}
	for in, want := range cases {
		got, err := parseRequest(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q\n got  %q (%v)\n want %q", in, got, err, want)
		}
	}
}

func TestParseRequestRejects(t *testing.T) {
	for _, in := range []string{"", "make me a sandwich", "add it to the queue"} {
		if steps, err := parseRequest(in); err == nil {
			t.Errorf("%q should fail, got %q", in, steps)
		}
	}
}

func TestBriefReplies(t *testing.T) {
	in := "Playing \"HUMBLE.\" by Kendrick Lamar on iPhone (0:03 of 2:57). Shuffle off, repeat off.\n" +
		"Added \"HUMBLE.\" by Kendrick Lamar to \"Gym\".\nAdded \"Levitating\" by Dua Lipa to the queue.\nRepeat off."
	want := `Playing "HUMBLE." by Kendrick Lamar. Added to "Gym". Queued. Repeat off.`
	if got := brief(in); got != want {
		t.Errorf("brief:\n got  %s\n want %s", got, want)
	}
}

func TestPlaySomeArtistOrPlaylist(t *testing.T) {
	f, c := setup(t)
	f.on("GET /v1/search", func(w http.ResponseWriter, r *http.Request, b map[string]any) {
		artist := map[string]any{"name": "Kendrick Lamar", "uri": "spotify:artist:K", "type": "artist"}
		if r.URL.Query().Get("q") == "lofi" {
			artist = map[string]any{"name": "Lofi Fruits Music", "uri": "spotify:artist:L", "type": "artist"}
		}
		jsonReply(200, map[string]any{
			"artists":   map[string]any{"items": []any{artist}},
			"playlists": map[string]any{"items": []any{nil, map[string]any{"name": "lofi beats", "uri": "spotify:playlist:P", "type": "playlist"}}},
		})(w, r, b)
	})
	f.on("PUT /v1/me/player/play", noContent)
	if out, err := run(t, c, "some", "kendrick"); err != nil || out != "Playing Kendrick Lamar." {
		t.Errorf("some kendrick: %q, %v", out, err)
	}
	if out, err := run(t, c, "some", "lofi"); err != nil || out != `Playing "lofi beats".` {
		t.Errorf("some lofi: %q, %v", out, err)
	}
}

func TestPlayPicksArtistOnExactName(t *testing.T) {
	f, c := setup(t)
	f.on("GET /v1/search", func(w http.ResponseWriter, r *http.Request, b map[string]any) {
		if r.URL.Query().Get("type") != "artist,track" {
			t.Errorf("type = %s", r.URL.Query().Get("type"))
		}
		jsonReply(200, map[string]any{
			"artists": map[string]any{"items": []map[string]any{{"name": "Kendrick Lamar", "uri": "spotify:artist:K", "type": "artist"}}},
			"tracks":  map[string]any{"items": []map[string]any{{"name": "HUMBLE.", "uri": "spotify:track:H", "type": "track"}}},
		})(w, r, b)
	})
	f.on("PUT /v1/me/player/play", noContent)
	if out, err := run(t, c, "play", "kendrick lamar"); err != nil || out != "Playing Kendrick Lamar." {
		t.Fatalf("got %q, %v", out, err)
	}
	if out, err := run(t, c, "play", "humble"); err != nil || out != `Playing "HUMBLE.".` {
		t.Fatalf("got %q, %v", out, err)
	}
}

// Grok Bot's computer (spot mcp --simple, SPOT_REMOTE_URL) -> home server
// (spot serve) -> Spotify: the whole chain in one test.
func TestRemoteChainThroughHomeServer(t *testing.T) {
	f, c := setup(t)
	f.on("GET /v1/search", jsonReply(200, map[string]any{"artists": map[string]any{"items": []map[string]any{
		{"name": "Drake", "uri": "spotify:artist:D", "type": "artist"}}}}))
	f.on("PUT /v1/me/player/play", noContent)
	f.on("POST /v1/me/player/next", noContent)
	home := httptest.NewServer(serveMux(c, "tok123"))
	defer home.Close()

	grokCfg := Config{RemoteURL: home.URL, ServeToken: "tok123", Dir: t.TempDir()}
	replies := mcpSession(t, grokCfg,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"spotify","arguments":{"request":"play some drake and skip"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"spotify","arguments":{"request":"make me a sandwich"}}}`,
	)
	checkSimpleMode(t, grokCfg)

	text, isErr := toolText(t, replies[2])
	if isErr || text != "Playing Drake. Skipped." {
		t.Errorf("say via home: %q %v", text, isErr)
	}
	if text, isErr := toolText(t, replies[3]); !isErr || !strings.Contains(text, "Didn't understand") {
		t.Errorf("unknown request: %q %v", text, isErr)
	}

	// Wrong token is refused by the home server.
	bad := Config{RemoteURL: home.URL, ServeToken: "nope"}
	if _, err := runRemote(context.Background(), bad, []string{"next"}); err == nil || !strings.Contains(err.Error(), "rejected the token") {
		t.Errorf("wrong token: %v", err)
	}
}

// checkSimpleMode: --simple lists exactly one tool.
func checkSimpleMode(t *testing.T, cfg Config) {
	var out strings.Builder
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n")
	if err := runMCP(cfg, []string{"--simple"}, in, &out); err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	json.Unmarshal([]byte(out.String()), &r)
	if len(r.Result.Tools) != 1 || r.Result.Tools[0]["name"] != "spotify" {
		t.Errorf("--simple tools = %v", r.Result.Tools)
	}
}

func TestQuietModeThroughHomeServer(t *testing.T) {
	f, c := setup(t)
	f.on("POST /v1/me/player/next", noContent)
	f.on("PUT /v1/me/player/pause", noContent)
	f.on("GET /v1/me/player", jsonReply(200, map[string]any{"is_playing": true,
		"device": map[string]any{"name": "iPhone"},
		"item":   map[string]any{"name": "HUMBLE.", "type": "track", "uri": "spotify:track:H", "artists": []map[string]any{{"name": "Kendrick Lamar"}}}}))
	home := httptest.NewServer(serveMux(c, "tok"))
	defer home.Close()
	grokCfg := Config{RemoteURL: home.URL, ServeToken: "tok", Dir: t.TempDir()}

	var out strings.Builder
	in := strings.NewReader(strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"spotify","arguments":{"request":"skip"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"spotify","arguments":{"request":"skip, what's playing"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"spotify","arguments":{"request":"blorp"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`,
	}, "\n") + "\n")
	if err := runMCP(grokCfg, []string{"--quiet"}, in, &out); err != nil {
		t.Fatal(err)
	}
	got := map[float64]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var r map[string]any
		json.Unmarshal([]byte(line), &r)
		got[r["id"].(float64)] = r
	}
	if text, isErr := toolText(t, got[1]); isErr || text != "ok" {
		t.Errorf("quiet action: %q %v", text, isErr)
	}
	if text, _ := toolText(t, got[2]); text != `Playing "HUMBLE." by Kendrick Lamar.` {
		t.Errorf("quiet question should still answer: %q", text)
	}
	if text, isErr := toolText(t, got[3]); !isErr || !strings.Contains(text, "Didn't understand") {
		t.Errorf("quiet error should still explain: %q %v", text, isErr)
	}
	tools := got[4]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || !strings.Contains(tools[0].(map[string]any)["description"].(string), "reply with nothing") {
		t.Errorf("quiet tool = %v", tools)
	}
}
