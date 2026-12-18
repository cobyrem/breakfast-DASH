package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var apiBase = "https://api.spotify.com/v1"

// Client talks to the Spotify Web API. One Client is safe to share between
// requests ("spot serve" does), and it reuses its connection to Spotify.
type Client struct {
	cfg Config
	hc  *http.Client
	mu  sync.Mutex
	tok *Token
}

func newClient(cfg Config) (*Client, error) {
	if cfg.ClientID == "" {
		return nil, errors.New("no Client ID: run `spot login YOUR_CLIENT_ID` first")
	}
	tok, err := loadToken(cfg)
	if err != nil {
		return nil, err
	}
	return &Client{cfg: cfg, hc: &http.Client{Timeout: 15 * time.Second}, tok: tok}, nil
}

// accessToken returns a valid bearer token, refreshing it when it is about to
// expire (or when force is set after Spotify rejected it).
func (c *Client) accessToken(ctx context.Context, force bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !force && c.tok.AccessToken != "" && time.Until(c.tok.ExpiresAt) > time.Minute {
		return c.tok.AccessToken, nil
	}
	tr, err := requestToken(ctx, c.hc, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {c.tok.RefreshToken},
		"client_id":     {c.cfg.ClientID},
	})
	if err != nil {
		return "", fmt.Errorf("%w; if this keeps happening, run `spot login` again", err)
	}
	c.tok.AccessToken = tr.AccessToken
	if tr.RefreshToken != "" {
		c.tok.RefreshToken = tr.RefreshToken
	}
	c.tok.ExpiresAt = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	if err := saveToken(c.cfg, c.tok); err != nil {
		return "", fmt.Errorf("couldn't save the refreshed token: %w", err)
	}
	return c.tok.AccessToken, nil
}

// APIError is an error reply from the Web API.
type APIError struct {
	Status  int
	Message string
	Reason  string
}

func (e *APIError) Error() string {
	low := strings.ToLower(e.Message)
	switch {
	case e.Reason == "NO_ACTIVE_DEVICE" || strings.Contains(low, "no active device"):
		return errNoDevice.Error()
	case e.Reason == "PREMIUM_REQUIRED" || (e.Status == http.StatusForbidden && strings.Contains(low, "premium")):
		return "Spotify says this needs Premium (playback control and, since 2026, developer apps require it)."
	case e.Status == http.StatusForbidden && strings.Contains(low, "restriction"):
		return "Spotify didn't allow that right now (" + e.Message + ")."
	case e.Status == http.StatusForbidden:
		return fmt.Sprintf("Spotify refused the request (403: %s). Check that your Spotify account is listed under User Management for your app in the developer dashboard.", e.Message)
	case e.Status == http.StatusTooManyRequests:
		return "Spotify is rate-limiting requests. Try again in a minute."
	case e.Status == http.StatusUnauthorized:
		return "Spotify rejected the login (" + e.Message + "). Run `spot login` again."
	}
	return fmt.Sprintf("Spotify error %d: %s", e.Status, e.Message)
}

var errNoDevice = errors.New("No Spotify device is online. Open the Spotify app on your iPhone, then try again.")

func parseAPIError(status int, body []byte) *APIError {
	var r struct {
		Error struct {
			Message string `json:"message"`
			Reason  string `json:"reason"`
		} `json:"error"`
	}
	e := &APIError{Status: status}
	if json.Unmarshal(body, &r) == nil && r.Error.Message != "" {
		e.Message, e.Reason = r.Error.Message, r.Error.Reason
	} else if s := strings.TrimSpace(string(body)); s != "" && len(s) < 300 {
		e.Message = s
	} else {
		e.Message = http.StatusText(status)
	}
	return e
}

// isStatus reports whether err is an APIError with one of the given statuses.
func isStatus(err error, statuses ...int) bool {
	var ae *APIError
	if !errors.As(err, &ae) {
		return false
	}
	for _, s := range statuses {
		if ae.Status == s {
			return true
		}
	}
	return false
}

// do sends one API request. body (if any) is sent as JSON; out (if any)
// receives the decoded JSON reply. It retries once on an expired token and
// briefly on rate limiting.
func (c *Client) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	force := false
	for attempt := 0; ; attempt++ {
		tok, err := c.accessToken(ctx, force)
		if err != nil {
			return err
		}
		u := apiBase + path
		if len(q) > 0 {
			u += "?" + q.Encode()
		}
		var rdr io.Reader
		if payload != nil {
			rdr = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rdr)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.hc.Do(req)
		if err != nil {
			return fmt.Errorf("couldn't reach Spotify: %w", err)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("couldn't read Spotify's reply: %w", err)
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized && attempt == 0:
			force = true
			continue
		case resp.StatusCode == http.StatusTooManyRequests && attempt < 2:
			wait, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			if wait > 5 {
				return parseAPIError(resp.StatusCode, data)
			}
			select {
			case <-time.After(time.Duration(wait+1) * time.Second):
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		case resp.StatusCode >= 300:
			return parseAPIError(resp.StatusCode, data)
		}
		if out != nil && len(bytes.TrimSpace(data)) > 0 {
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("unexpected reply from Spotify: %w", err)
			}
		}
		return nil
	}
}

// Device is a Spotify Connect device (your iPhone, a speaker, a computer).
type Device struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	IsActive       bool   `json:"is_active"`
	IsRestricted   bool   `json:"is_restricted"`
	VolumePercent  *int   `json:"volume_percent"`
	SupportsVolume bool   `json:"supports_volume"`
}

func (c *Client) devices(ctx context.Context) ([]Device, error) {
	var r struct {
		Devices []Device `json:"devices"`
	}
	err := c.do(ctx, http.MethodGet, "/me/player/devices", nil, nil, &r)
	return r.Devices, err
}

// chooseDevice picks where to play when nothing is active: the device named
// in SPOTIFY_DEVICE, else an active one, else a phone, else the first one.
func chooseDevice(devs []Device, want string) (*Device, error) {
	var usable []Device
	for _, d := range devs {
		if d.ID != "" && !d.IsRestricted {
			usable = append(usable, d)
		}
	}
	if len(usable) == 0 {
		return nil, errNoDevice
	}
	if want = strings.ToLower(strings.TrimSpace(want)); want != "" {
		for i := range usable {
			if strings.Contains(strings.ToLower(usable[i].Name), want) {
				return &usable[i], nil
			}
		}
	}
	for i := range usable {
		if usable[i].IsActive {
			return &usable[i], nil
		}
	}
	for i := range usable {
		if strings.EqualFold(usable[i].Type, "Smartphone") {
			return &usable[i], nil
		}
	}
	return &usable[0], nil
}

// playerCmd sends a playback command. If Spotify says no device is active,
// it retries once, aimed at the preferred device.
func (c *Client) playerCmd(ctx context.Context, method, path string, q url.Values, body any) error {
	err := c.do(ctx, method, path, q, body, nil)
	var ae *APIError
	if !errors.As(err, &ae) || !(ae.Reason == "NO_ACTIVE_DEVICE" || ae.Status == http.StatusNotFound) {
		return err
	}
	devs, derr := c.devices(ctx)
	if derr != nil {
		return derr
	}
	dev, derr := chooseDevice(devs, c.cfg.Device)
	if derr != nil {
		return derr
	}
	q2 := url.Values{}
	for k, v := range q {
		q2[k] = v
	}
	q2.Set("device_id", dev.ID)
	return c.do(ctx, method, path, q2, body, nil)
}

// Item is any Spotify object that comes back from search or playback:
// track, episode, artist, album, playlist, show or audiobook.
type Item struct {
	Name       string  `json:"name"`
	URI        string  `json:"uri"`
	ID         string  `json:"id"`
	Type       string  `json:"type"`
	DurationMS int     `json:"duration_ms"`
	Artists    []Named `json:"artists"`
	Album      *Item   `json:"album"`
	Show       *Item   `json:"show"`
	Owner      *struct {
		DisplayName string `json:"display_name"`
	} `json:"owner"`
	Publisher string  `json:"publisher"`
	Authors   []Named `json:"authors"`
}

type Named struct {
	Name string `json:"name"`
}

func joinNames(ns []Named) string {
	var s []string
	for _, n := range ns {
		if n.Name != "" {
			s = append(s, n.Name)
		}
	}
	return strings.Join(s, ", ")
}

// Describe gives a short, speakable description.
func (it *Item) Describe() string {
	q := fmt.Sprintf("%q", it.Name)
	switch it.Type {
	case "track", "album":
		if a := joinNames(it.Artists); a != "" {
			return q + " by " + a
		}
	case "episode":
		if it.Show != nil && it.Show.Name != "" {
			return q + " from " + it.Show.Name
		}
	case "playlist":
		if it.Owner != nil && it.Owner.DisplayName != "" {
			return q + " (playlist by " + it.Owner.DisplayName + ")"
		}
	case "show":
		if it.Publisher != "" {
			return q + " (podcast by " + it.Publisher + ")"
		}
	case "audiobook":
		if a := joinNames(it.Authors); a != "" {
			return q + " by " + a
		}
	case "artist":
		return it.Name
	}
	return q
}

// PlaybackState is the reply from GET /me/player.
type PlaybackState struct {
	Device       *Device `json:"device"`
	ShuffleState bool    `json:"shuffle_state"`
	RepeatState  string  `json:"repeat_state"`
	IsPlaying    bool    `json:"is_playing"`
	ProgressMS   int     `json:"progress_ms"`
	Item         *Item   `json:"item"`
}

// state returns nil (and no error) when nothing is playing anywhere.
func (c *Client) state(ctx context.Context) (*PlaybackState, error) {
	var s PlaybackState
	if err := c.do(ctx, http.MethodGet, "/me/player", url.Values{"additional_types": {"track,episode"}}, nil, &s); err != nil {
		return nil, err
	}
	if s.Device == nil && s.Item == nil {
		return nil, nil
	}
	return &s, nil
}
