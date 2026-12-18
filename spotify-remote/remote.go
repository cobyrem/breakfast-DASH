package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// When SPOT_REMOTE_URL is set (on Grok Bot's computer), spot doesn't talk to
// Spotify itself: it forwards every request to `spot serve` on your home
// server, which holds the Spotify login. One connection is reused.
var remoteHC = &http.Client{Timeout: 30 * time.Second}

func runRemote(ctx context.Context, cfg Config, args []string) (string, error) {
	if cfg.ServeToken == "" {
		return "", errors.New("SPOT_REMOTE_URL is set but SPOT_SERVE_TOKEN isn't: copy the token your home server printed into the config")
	}
	path, body := "/run", map[string]any{"args": args}
	if strings.EqualFold(args[0], "say") {
		rest, quiet := args[1:], false
		if len(rest) > 0 && rest[0] == "--quiet" {
			rest, quiet = rest[1:], true
		}
		path, body = "/say", map[string]any{"text": strings.Join(rest, " "), "quiet": quiet}
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfg.RemoteURL, "/")+path, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.ServeToken)
	resp, err := remoteHC.Do(req)
	if err != nil {
		return "", fmt.Errorf("couldn't reach your home server at %s: %w", cfg.RemoteURL, err)
	}
	defer resp.Body.Close()
	var r struct {
		OK   bool   `json:"ok"`
		Text string `json:"text"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if json.Unmarshal(data, &r) != nil {
		return "", fmt.Errorf("your home server answered %s, not spot (is the address right?)", resp.Status)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return "", errors.New("your home server rejected the token: check SPOT_SERVE_TOKEN matches on both machines")
	}
	if !r.OK {
		return "", errors.New(r.Text)
	}
	return r.Text, nil
}
