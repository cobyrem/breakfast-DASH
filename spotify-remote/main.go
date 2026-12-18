// spot controls Spotify playback on your phone through the Spotify Web API.
// It is a remote control: audio plays on whatever device runs the Spotify app
// (your iPhone), and spot tells Spotify's servers what that device should do.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const usage = `spot: control Spotify on your phone.

Setup
  spot login [CLIENT_ID]        Log in once (saves a refresh token)
  spot login start [CLIENT_ID]  Two-step login for bots: print the link...
  spot login finish <ADDRESS>   ...then finish with the address the browser ended on
  spot mcp [--simple]           Run as an MCP tool server (Grok Bot, Claude, ...)
                                --simple: one "spotify" tool that takes plain English
  spot mcp --quiet              Like --simple, but actions just return "ok"
  spot serve [ADDR]             HTTP server for your home machine (default 127.0.0.1:8787)

Plain English (no AI needed)
  spot say <request>            e.g. spot say "play some kendrick, skip, add this to gym"
  spot say --quiet <request>    Reply "ok" for actions; answer only questions and errors
  spot say --dry-run <request>  Show how it was understood without doing it

Playback
  spot status                   What's playing, on which device
  spot play [NAME|LINK]         Resume, or play an artist (exact name) or song
  spot pause | toggle
  spot next | prev
  spot shuffle [on|off]         No argument flips it
  spot repeat [off|track|all]   No argument cycles off -> all -> track
  spot volume <0-100|up|down>

Play something
  spot song <name>              Best-matching song (the album continues after it)
  spot artist <name>
  spot album <name>
  spot playlist <name>          Your own playlists first, then public ones
  spot liked                    Your Liked Songs
  spot dj                       Spotify's DJ
  spot podcast <name>
  spot episode <name>
  spot audiobook <name>

Queue and search
  spot queue                    Show what's up next
  spot add <song name | link>   Add to the queue
  spot search [--type T] [--limit N] <text>
                                T: track artist album playlist show episode audiobook
  spot recent                   Recently played

Library and playlists
  spot like | unlike [song]     Current song unless a song is named
  spot playlists                List your playlists
  spot newplaylist <name>
  spot addto <playlist> [song]  Add the current song (or the named one)
  spot removefrom <playlist> [song]
  spot top [tracks|artists]
  spot following | albums | shows

Devices
  spot devices
  spot transfer <device name>   Move playback, e.g. "spot transfer iphone"

Settings live in the config file printed by "spot login" and can be
overridden with environment variables:
  SPOTIFY_CLIENT_ID     your app's Client ID (required)
  SPOTIFY_DEVICE        preferred device name, e.g. "iPhone" (optional)
  SPOTIFY_REDIRECT_URI  default http://127.0.0.1:8888/callback
  SPOT_SERVE_TOKEN      access token for "spot serve" (made on first start)
  SPOT_REMOTE_URL       send every command to a home server running "spot serve"
  SPOT_CONFIG_DIR       where config and token are kept
  PLAYLIST_<NAME>       a playlist link for "play <name>", for Spotify-made
                        playlists search can't find, e.g.
                        PLAYLIST_DISCOVER_WEEKLY=https://open.spotify.com/playlist/...
`

// Config holds settings from the config file, overridden by the environment.
type Config struct {
	ClientID    string
	RedirectURI string
	Device      string
	ServeToken  string
	RemoteURL   string
	Dir         string
	// Playlists are named shortcuts from PLAYLIST_<NAME>=<link> lines, keyed by
	// lowercased name with spaces: PLAYLIST_DISCOVER_WEEKLY -> "discover weekly".
	Playlists map[string]string
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return
	}
	cfg, err := loadConfig()
	if err != nil {
		fail(err)
	}
	switch strings.ToLower(args[0]) {
	case "login":
		err = runLogin(cfg, args[1:], os.Stdin, os.Stdout)
	case "serve":
		err = runServe(cfg, args[1:])
	case "mcp":
		err = runMCP(cfg, args[1:], os.Stdin, os.Stdout)
	case "say":
		if len(args) > 1 && args[1] == "--dry-run" { // show how words are understood; no Spotify calls
			var steps [][]string
			if steps, err = parseRequest(strings.Join(args[2:], " ")); err == nil {
				fmt.Print(describeSteps(steps))
			}
			break
		}
		err = runCommand(cfg, args)
	default:
		err = runCommand(cfg, args)
	}
	if err != nil {
		fail(err)
	}
}

// runCommand runs one command here, or on the home server if SPOT_REMOTE_URL is set.
func runCommand(cfg Config, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if cfg.RemoteURL != "" {
		text, err := runRemote(ctx, cfg, args)
		if text != "" {
			fmt.Println(text)
		}
		return err
	}
	c, err := newClient(cfg)
	if err != nil {
		return err
	}
	return c.run(ctx, args, os.Stdout)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func loadConfig() (Config, error) {
	dir := os.Getenv("SPOT_CONFIG_DIR")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return Config{}, fmt.Errorf("can't find a config folder (set SPOT_CONFIG_DIR): %w", err)
		}
		dir = filepath.Join(base, "spot")
	}
	file, err := readConfigFile(filepath.Join(dir, "config"))
	if err != nil {
		return Config{}, err
	}
	get := func(key, def string) string {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
		if v := file[key]; v != "" {
			return v
		}
		return def
	}
	playlists := map[string]string{}
	for k, v := range file {
		if name, ok := strings.CutPrefix(k, "PLAYLIST_"); ok && toURI(v) != "" {
			playlists[shortcutName(name)] = toURI(v)
		}
	}
	return Config{
		Playlists:   playlists,
		ClientID:    get("SPOTIFY_CLIENT_ID", ""),
		RedirectURI: get("SPOTIFY_REDIRECT_URI", "http://127.0.0.1:8888/callback"),
		Device:      get("SPOTIFY_DEVICE", ""),
		ServeToken:  get("SPOT_SERVE_TOKEN", ""),
		RemoteURL:   get("SPOT_REMOTE_URL", ""),
		Dir:         dir,
	}, nil
}

// readConfigFile reads KEY=VALUE lines; a missing file is not an error.
func readConfigFile(path string) (map[string]string, error) {
	out := map[string]string{}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return out, sc.Err()
}

// saveConfigValue sets one KEY=VALUE line in the config file, keeping the rest.
func saveConfigValue(dir, key, value string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, "config")
	var lines []string
	if b, err := os.ReadFile(path); err == nil {
		lines = strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	}
	found := false
	for i, l := range lines {
		if k, _, ok := strings.Cut(l, "="); ok && strings.TrimSpace(k) == key {
			lines[i] = key + "=" + value
			found = true
		}
	}
	if !found {
		lines = append(lines, key+"="+value)
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}
