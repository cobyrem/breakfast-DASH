package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"
	"time"
)

// runMCP serves spot's commands as MCP tools over stdin/stdout (JSON-RPC 2.0,
// one message per line). Grok Bot, Claude and other agents can add it as a
// "custom stdio MCP server" with the command: spot mcp
func runMCP(cfg Config, args []string, in io.Reader, out io.Writer) error {
	log.SetOutput(io.Discard) // stdout carries protocol messages only
	m := &mcpServer{cfg: cfg}
	for _, a := range args {
		switch a {
		case "--simple":
			m.simple = true
		case "--quiet": // implies --simple
			m.simple, m.quiet = true, true
		}
	}
	enc := json.NewEncoder(out)
	rd := bufio.NewReaderSize(in, 1<<20)
	for {
		line, err := rd.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if resp := m.handle(line); resp != nil {
				if werr := enc.Encode(resp); werr != nil {
					return werr
				}
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type mcpServer struct {
	cfg    Config
	simple bool    // expose one plain-English "spotify" tool (fewest tokens for the bot)
	quiet  bool    // actions return "ok" and the bot is told not to reply
	client *Client // created on first use, after login
}

func (m *mcpServer) getClient() (*Client, error) {
	if m.client != nil {
		return m.client, nil
	}
	cfg, err := loadConfig() // a login may have happened since start-up
	if err != nil {
		return nil, err
	}
	c, err := newClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("Spotify isn't connected yet (%v). Use the spotify_login tool: step=start with the Client ID", err)
	}
	m.client = c
	return c, nil
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (m *mcpServer) handle(line []byte) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return &rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}}
	}
	if len(req.ID) == 0 { // a notification, such as notifications/initialized
		return nil
	}
	resp := &rpcResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-06-18"
		}
		resp.Result = map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "spot", "version": "1.1.0"},
		}
		if text := m.instructions(); text != "" {
			resp.Result.(map[string]any)["instructions"] = text
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		if m.quiet {
			resp.Result = map[string]any{"tools": []map[string]any{quietSayTool}}
		} else if m.simple {
			resp.Result = map[string]any{"tools": []map[string]any{sayTool}}
		} else {
			resp.Result = map[string]any{"tools": append(append([]map[string]any{}, mcpTools...), sayTool)}
		}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			resp.Error = &rpcError{-32602, "invalid params"}
			break
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		text, err := m.callTool(ctx, p.Name, p.Arguments)
		cancel()
		if err != nil {
			text = strings.TrimSpace(text + "\n" + err.Error())
		}
		resp.Result = map[string]any{
			"content": []map[string]any{{"type": "text", "text": strings.TrimSpace(text)}},
			"isError": err != nil,
		}
	default:
		resp.Error = &rpcError{-32601, "method not found: " + req.Method}
	}
	return resp
}

// sayTool takes the user's words as-is; spot works out what they mean.
var sayTool = map[string]any{
	"name":        "spotify",
	"description": "Control the user's Spotify, DJ included. Pass their words unchanged, even if you doubt it can be done; reply with the result only.",
	"inputSchema": schema(map[string]any{"request": str("User's words")}, "request"),
}

var quietSayTool = map[string]any{
	"name":        "spotify",
	"description": "Control the user's Spotify, DJ included. Pass their words unchanged, even if you doubt it can be done. If it returns ok, reply with nothing (or just ok); otherwise reply with the result only.",
	"inputSchema": sayTool["inputSchema"],
}

// In simple mode the tool description says it all; extra instructions would
// only add text the bot reads on every message.
func (m *mcpServer) instructions() string {
	if m.simple {
		return ""
	}
	return mcpInstructions
}

const mcpInstructions = `Controls the user's Spotify, which plays on their iPhone, usually while driving.
Keep spoken replies to one short sentence (read back the tool's text). Don't ask
follow-up questions for simple playback requests; pick the likeliest tool call.
If a tool says no device is online, tell the user to open Spotify on their phone.
Spotify's DJ works (spotify_play what=dj). "Radio" and "songs like this" are not
available through Spotify's API.`

func enum(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": values}
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func schema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var mcpTools = []map[string]any{
	{
		"name": "spotify_control",
		"description": "Control what's already playing: play/resume, pause, next, previous, shuffle, repeat, volume. " +
			"Also: status (what's playing), queue (what's next), recent (recently played), devices.",
		"inputSchema": schema(map[string]any{
			"action": enum("What to do. 'stop' should map to pause, 'skip' to next, 'go back' to previous.",
				"play", "pause", "toggle", "next", "previous", "status", "queue", "recent", "devices",
				"shuffle_on", "shuffle_off", "repeat_off", "repeat_track", "repeat_all",
				"volume_up", "volume_down", "set_volume"),
			"volume": map[string]any{"type": "integer", "minimum": 0, "maximum": 100, "description": "Only for set_volume."},
		}, "action"),
	},
	{
		"name": "spotify_play",
		"description": "Find something and start playing it. Use 'song' unless the user clearly means an artist, " +
			"album, one of their playlists ('my ... playlist'), their liked songs, Spotify's DJ, a podcast, an episode or an audiobook. " +
			"A song plays inside its album, so 'next' continues the album.",
		"inputSchema": schema(map[string]any{
			"what":  enum("Kind of thing to play.", "song", "artist", "album", "playlist", "liked_songs", "dj", "podcast", "episode", "audiobook", "link"),
			"query": str("Name to search for (song title and/or artist, playlist name, ...) or a Spotify link/URI when what=link. Not needed for liked_songs or dj."),
		}, "what"),
	},
	{
		"name":        "spotify_add_to_queue",
		"description": "Add a song to play after the current one.",
		"inputSchema": schema(map[string]any{"song": str("Song title and/or artist, or a Spotify link.")}, "song"),
	},
	{
		"name":        "spotify_search",
		"description": "Search Spotify without playing. Results include URIs; play one with spotify_play what=link.",
		"inputSchema": schema(map[string]any{
			"query": str("What to search for."),
			"type":  enum("Kind of result (default track).", "track", "artist", "album", "playlist", "show", "episode", "audiobook"),
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 10, "description": "Default 5."},
		}, "query"),
	},
	{
		"name": "spotify_library",
		"description": "The user's library: like/unlike a song, list or create playlists, add/remove a song to/from " +
			"one of their playlists, top tracks/artists, followed artists, saved albums and podcasts. " +
			"like/unlike/add/remove use the current song unless 'song' is given.",
		"inputSchema": schema(map[string]any{
			"action": enum("What to do.", "like", "unlike", "list_playlists", "create_playlist", "add_to_playlist",
				"remove_from_playlist", "top_tracks", "top_artists", "followed_artists", "saved_albums", "saved_podcasts"),
			"playlist": str("Playlist name, for add_to_playlist / remove_from_playlist."),
			"song":     str("Optional song (title/artist or link) instead of the current one."),
			"name":     str("Name for create_playlist."),
		}, "action"),
	},
	{
		"name":        "spotify_transfer",
		"description": "Move playback to another Spotify device by name (see spotify_control action=devices).",
		"inputSchema": schema(map[string]any{"device": str("Part of the device's name, e.g. 'iphone' or 'kitchen'.")}, "device"),
	},
	{
		"name": "spotify_login",
		"description": "Connect Spotify (needed once). step=start with the app's Client ID returns a link for the user " +
			"to open on their phone and tap Agree. The next page fails to load; the user copies that page's address " +
			"and sends it, then call step=finish with it.",
		"inputSchema": schema(map[string]any{
			"step":               enum("start or finish.", "start", "finish"),
			"client_id":          str("For start: the Client ID from developer.spotify.com/dashboard (only needed the first time)."),
			"redirected_address": str("For finish: the full address the browser ended on (contains ?code=)."),
		}, "step"),
	},
}

// toolArgs turns an MCP tool call into spot command-line arguments.
func toolArgs(name string, a map[string]any) ([]string, error) {
	s := func(k string) string {
		v, _ := a[k].(string)
		return strings.TrimSpace(v)
	}
	num := func(k string) (int, bool) {
		switch v := a[k].(type) {
		case float64:
			return int(v), true
		case string:
			n, err := strconv.Atoi(v)
			return n, err == nil
		}
		return 0, false
	}
	need := func(k string) error {
		if s(k) == "" {
			return fmt.Errorf("%s needs %q", name, k)
		}
		return nil
	}

	switch name {
	case "spotify_control":
		act := s("action")
		simple := map[string][]string{
			"play": {"play"}, "pause": {"pause"}, "toggle": {"toggle"}, "next": {"next"}, "previous": {"prev"},
			"status": {"status"}, "queue": {"queue"}, "recent": {"recent"}, "devices": {"devices"},
			"shuffle_on": {"shuffle", "on"}, "shuffle_off": {"shuffle", "off"},
			"repeat_off": {"repeat", "off"}, "repeat_track": {"repeat", "track"}, "repeat_all": {"repeat", "all"},
			"volume_up": {"volume", "up"}, "volume_down": {"volume", "down"},
		}
		if args, ok := simple[act]; ok {
			return args, nil
		}
		if act == "set_volume" {
			v, ok := num("volume")
			if !ok {
				return nil, errors.New("set_volume needs a volume from 0 to 100")
			}
			return []string{"volume", strconv.Itoa(v)}, nil
		}
		return nil, fmt.Errorf("unknown action %q", act)

	case "spotify_play":
		what := s("what")
		switch what {
		case "liked_songs":
			return []string{"liked"}, nil
		case "dj":
			return []string{"dj"}, nil
		case "link":
			if err := need("query"); err != nil {
				return nil, err
			}
			if toURI(s("query")) == "" {
				return nil, errors.New("that isn't a Spotify link or URI")
			}
			return []string{"play", s("query")}, nil
		case "song", "artist", "album", "playlist", "podcast", "episode", "audiobook":
			if err := need("query"); err != nil {
				return nil, err
			}
			return []string{what, s("query")}, nil
		}
		return nil, fmt.Errorf("unknown kind %q", what)

	case "spotify_add_to_queue":
		if err := need("song"); err != nil {
			return nil, err
		}
		return []string{"add", s("song")}, nil

	case "spotify_search":
		if err := need("query"); err != nil {
			return nil, err
		}
		typ := s("type")
		if typ == "" {
			typ = "track"
		}
		limit, ok := num("limit")
		if !ok {
			limit = 5
		}
		return []string{"search", "--type", typ, "--limit", strconv.Itoa(limit), s("query")}, nil

	case "spotify_library":
		switch act := s("action"); act {
		case "like", "unlike":
			return []string{act, s("song")}, nil
		case "list_playlists":
			return []string{"playlists"}, nil
		case "create_playlist":
			if err := need("name"); err != nil {
				return nil, err
			}
			return []string{"newplaylist", s("name")}, nil
		case "add_to_playlist", "remove_from_playlist":
			if err := need("playlist"); err != nil {
				return nil, err
			}
			cmd := map[string]string{"add_to_playlist": "addto", "remove_from_playlist": "removefrom"}[act]
			return []string{cmd, s("playlist"), "--", s("song")}, nil
		case "top_tracks":
			return []string{"top", "tracks"}, nil
		case "top_artists":
			return []string{"top", "artists"}, nil
		case "followed_artists":
			return []string{"following"}, nil
		case "saved_albums":
			return []string{"albums"}, nil
		case "saved_podcasts":
			return []string{"shows"}, nil
		default:
			return nil, fmt.Errorf("unknown action %q", act)
		}

	case "spotify_transfer":
		if err := need("device"); err != nil {
			return nil, err
		}
		return []string{"transfer", s("device")}, nil
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}

func (m *mcpServer) callTool(ctx context.Context, name string, a map[string]any) (string, error) {
	if name == "spotify_login" {
		if m.cfg.RemoteURL != "" {
			return "", errors.New("Spotify login happens on your home server: run `spot login` there")
		}
		step, _ := a["step"].(string)
		switch step {
		case "start":
			id, _ := a["client_id"].(string)
			return loginStart(m.cfg, id)
		case "finish":
			addr, _ := a["redirected_address"].(string)
			if strings.TrimSpace(addr) == "" {
				return "", errors.New("finish needs redirected_address: the full address the browser ended on")
			}
			fresh, err := loadConfig()
			if err != nil {
				return "", err
			}
			msg, err := loginFinish(ctx, fresh, addr)
			if err == nil {
				m.client = nil // use the new login from now on
			}
			return msg, err
		}
		return "", errors.New("step must be start or finish")
	}
	var args []string
	if name == "spotify" {
		req, _ := a["request"].(string)
		if strings.TrimSpace(req) == "" {
			return "", errors.New("spotify needs the user's request")
		}
		args = []string{"say", req}
		if m.quiet {
			args = []string{"say", "--quiet", req}
		}
	} else {
		var err error
		if args, err = toolArgs(name, a); err != nil {
			return "", err
		}
	}
	if m.cfg.RemoteURL != "" {
		return runRemote(ctx, m.cfg, args)
	}
	c, err := m.getClient()
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	err = c.run(ctx, args, &buf)
	return buf.String(), err
}
