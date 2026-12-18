package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// mcpSession sends JSON-RPC lines to `spot mcp` and returns the replies by id.
func mcpSession(t *testing.T, cfg Config, msgs ...string) map[float64]map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := runMCP(cfg, nil, strings.NewReader(strings.Join(msgs, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	replies := map[float64]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("stdout must only carry JSON-RPC, got %q", line)
		}
		id, _ := r["id"].(float64)
		replies[id] = r
	}
	return replies
}

func toolText(t *testing.T, r map[string]any) (string, bool) {
	t.Helper()
	res, ok := r["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result in %v", r)
	}
	content := res["content"].([]any)[0].(map[string]any)
	return content["text"].(string), res["isError"].(bool)
}

// loggedIn points loadConfig at the fake account set up by setup().
func loggedIn(t *testing.T, c *Client) Config {
	t.Setenv("SPOT_CONFIG_DIR", c.cfg.Dir)
	t.Setenv("SPOTIFY_CLIENT_ID", "")
	saveConfigValue(c.cfg.Dir, "SPOTIFY_CLIENT_ID", "cid")
	if err := saveToken(c.cfg, c.tok); err != nil {
		t.Fatal(err)
	}
	cfg, _ := loadConfig()
	return cfg
}

func TestMCPHandshakeListAndCall(t *testing.T) {
	f, c := setup(t)
	cfg := loggedIn(t, c)
	f.on("POST /v1/me/player/next", noContent)
	f.on("GET /v1/search", jsonReply(200, map[string]any{"artists": map[string]any{"items": []map[string]any{
		{"name": "Drake", "uri": "spotify:artist:D1", "type": "artist"}}}}))
	f.on("PUT /v1/me/player/play", noContent)

	replies := mcpSession(t, cfg,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"grok","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"spotify_control","arguments":{"action":"next"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"spotify_play","arguments":{"what":"artist","query":"drake"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"spotify_play","arguments":{"what":"song"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"bogus"}`,
		`{"jsonrpc":"2.0","id":7,"method":"ping"}`,
	)
	if len(replies) != 7 {
		t.Fatalf("expected 7 replies (none for the notification), got %d", len(replies))
	}
	init := replies[1]["result"].(map[string]any)
	if init["protocolVersion"] != "2025-06-18" || init["capabilities"].(map[string]any)["tools"] == nil {
		t.Errorf("initialize = %v", init)
	}
	tools := replies[2]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 8 {
		t.Errorf("tools = %d", len(tools))
	}
	for _, tl := range tools {
		m := tl.(map[string]any)
		if m["name"] == "" || m["inputSchema"].(map[string]any)["type"] != "object" {
			t.Errorf("bad tool %v", m)
		}
	}
	if text, isErr := toolText(t, replies[3]); isErr || text != "Skipped to the next track." {
		t.Errorf("next: %q %v", text, isErr)
	}
	if text, isErr := toolText(t, replies[4]); isErr || text != "Playing Drake." {
		t.Errorf("artist: %q %v", text, isErr)
	}
	if text, isErr := toolText(t, replies[5]); !isErr || !strings.Contains(text, "query") {
		t.Errorf("missing query should be a tool error: %q %v", text, isErr)
	}
	if replies[6]["error"].(map[string]any)["code"] != float64(-32601) {
		t.Errorf("bogus method: %v", replies[6])
	}
}

func TestMCPLoginInTwoSteps(t *testing.T) {
	f, c := setup(t)
	t.Setenv("SPOT_CONFIG_DIR", c.cfg.Dir)
	t.Setenv("SPOTIFY_CLIENT_ID", "")
	cfg, _ := loadConfig()
	f.on("POST /api/token", func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		r.ParseForm()
		if r.Form.Get("code") != "C0DE" || r.Form.Get("client_id") != "my-id" || r.Form.Get("code_verifier") == "" {
			t.Errorf("exchange form: %v", r.Form)
		}
		jsonReply(200, map[string]any{"access_token": "a", "refresh_token": "r", "expires_in": 3600})(w, r, nil)
	})
	f.on("GET /v1/me", jsonReply(200, map[string]any{"id": "u1", "display_name": "Coby"}))
	f.on("POST /v1/me/player/next", noContent)

	m := &mcpServer{cfg: cfg}
	call := func(name string, args map[string]any) (string, error) {
		return m.callTool(context.Background(), name, args)
	}
	if _, err := call("spotify_control", map[string]any{"action": "next"}); err == nil || !strings.Contains(err.Error(), "spotify_login") {
		t.Fatalf("before login: %v", err)
	}
	text, err := call("spotify_login", map[string]any{"step": "start", "client_id": "my-id"})
	if err != nil || !strings.Contains(text, "tap Agree") {
		t.Fatalf("start: %q %v", text, err)
	}
	state := text[strings.Index(text, "state=")+6:]
	state = state[:strings.IndexAny(state, "&\n")]

	if _, err := call("spotify_login", map[string]any{"step": "finish", "redirected_address": "http://127.0.0.1:8888/callback?code=C0DE&state=wrong"}); err == nil {
		t.Fatal("a wrong state must be rejected")
	}
	text, err = call("spotify_login", map[string]any{"step": "finish", "redirected_address": "http://127.0.0.1:8888/callback?code=C0DE&state=" + state})
	if err != nil || !strings.Contains(text, "Logged in to Spotify as Coby") {
		t.Fatalf("finish: %q %v", text, err)
	}
	if text, err := call("spotify_control", map[string]any{"action": "next"}); err != nil || text != "Skipped to the next track.\n" {
		t.Fatalf("after login: %q %v", text, err)
	}
}

func TestToolArgs(t *testing.T) {
	cases := []struct {
		tool string
		args map[string]any
		want []string
	}{
		{"spotify_control", map[string]any{"action": "previous"}, []string{"prev"}},
		{"spotify_control", map[string]any{"action": "set_volume", "volume": float64(35)}, []string{"volume", "35"}},
		{"spotify_control", map[string]any{"action": "repeat_all"}, []string{"repeat", "all"}},
		{"spotify_play", map[string]any{"what": "liked_songs"}, []string{"liked"}},
		{"spotify_play", map[string]any{"what": "dj"}, []string{"dj"}},
		{"spotify_play", map[string]any{"what": "playlist", "query": "Road Trip"}, []string{"playlist", "Road Trip"}},
		{"spotify_play", map[string]any{"what": "link", "query": "https://open.spotify.com/album/A1"}, []string{"play", "https://open.spotify.com/album/A1"}},
		{"spotify_add_to_queue", map[string]any{"song": "levitating"}, []string{"add", "levitating"}},
		{"spotify_search", map[string]any{"query": "taylor", "type": "artist"}, []string{"search", "--type", "artist", "--limit", "5", "taylor"}},
		{"spotify_library", map[string]any{"action": "add_to_playlist", "playlist": "Road Trip"}, []string{"addto", "Road Trip", "--", ""}},
		{"spotify_library", map[string]any{"action": "remove_from_playlist", "playlist": "Gym", "song": "x"}, []string{"removefrom", "Gym", "--", "x"}},
		{"spotify_library", map[string]any{"action": "like"}, []string{"like", ""}},
		{"spotify_library", map[string]any{"action": "saved_podcasts"}, []string{"shows"}},
		{"spotify_transfer", map[string]any{"device": "kitchen"}, []string{"transfer", "kitchen"}},
	}
	for _, tc := range cases {
		got, err := toolArgs(tc.tool, tc.args)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s %v = %q, %v; want %q", tc.tool, tc.args, got, err, tc.want)
		}
	}
	if _, err := toolArgs("spotify_play", map[string]any{"what": "link", "query": "not a link"}); err == nil {
		t.Error("a non-link should be rejected")
	}
}

func TestAddToPlaylistViaToolUsesCurrentSong(t *testing.T) {
	f, c := setup(t)
	myPlaylistsAndNowPlaying(f)
	f.on("POST /v1/playlists/P1/items", jsonReply(201, map[string]any{"snapshot_id": "s"}))
	args, _ := toolArgs("spotify_library", map[string]any{"action": "add_to_playlist", "playlist": "road trip"})
	if out, err := run(t, c, args...); err != nil || out != `Added "Song" to "Road Trip".` {
		t.Fatalf("got %q, %v", out, err)
	}
}
