package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var accountsBase = "https://accounts.spotify.com"

// Permissions spot asks for. Everything here is needed by some command.
var scopes = []string{
	"user-read-playback-state",
	"user-modify-playback-state",
	"user-read-currently-playing",
	"user-read-recently-played",
	"user-library-read",
	"user-library-modify",
	"playlist-read-private",
	"playlist-read-collaborative",
	"playlist-modify-private",
	"playlist-modify-public",
	"user-top-read",
	"user-follow-read",
}

// Token is what spot stores between runs. The access token is the
// "bearer token" (valid one hour); the refresh token gets a new one.
type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
	UserID       string    `json:"user_id,omitempty"`
}

func tokenPath(cfg Config) string { return filepath.Join(cfg.Dir, "token.json") }

func loadToken(cfg Config) (*Token, error) {
	b, err := os.ReadFile(tokenPath(cfg))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("not logged in yet: run `spot login` first")
	}
	if err != nil {
		return nil, err
	}
	var t Token
	if err := json.Unmarshal(b, &t); err != nil || t.RefreshToken == "" {
		return nil, fmt.Errorf("token file %s is damaged: run `spot login` again", tokenPath(cfg))
	}
	return &t, nil
}

func saveToken(cfg Config, t *Token) error {
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	tmp := tokenPath(cfg) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, tokenPath(cfg))
}

func randString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int    `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func requestToken(ctx context.Context, hc *http.Client, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, accountsBase+"/api/token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach Spotify: %w", err)
	}
	defer resp.Body.Close()
	var tr tokenResponse
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tr)
	if resp.StatusCode != http.StatusOK || tr.AccessToken == "" {
		msg := strings.TrimSpace(tr.Error + ": " + tr.ErrorDescription)
		if tr.Error == "" {
			msg = resp.Status
		}
		return nil, fmt.Errorf("Spotify sign-in failed (%s)", msg)
	}
	return &tr, nil
}

type callbackResult struct {
	code string
	err  error
}

func parseCallback(q url.Values, state string) callbackResult {
	if e := q.Get("error"); e != "" {
		return callbackResult{err: fmt.Errorf("Spotify sign-in was not completed: %s", e)}
	}
	if q.Get("state") != state {
		return callbackResult{err: errors.New("the pasted address is from a different sign-in attempt; run `spot login` again")}
	}
	if q.Get("code") == "" {
		return callbackResult{err: errors.New("the address has no ?code= in it")}
	}
	return callbackResult{code: q.Get("code")}
}

// setClientID records a Client ID given on the command line.
func setClientID(cfg *Config, id string) error {
	if id = strings.TrimSpace(id); id != "" {
		cfg.ClientID = id
		if err := saveConfigValue(cfg.Dir, "SPOTIFY_CLIENT_ID", id); err != nil {
			return err
		}
	}
	if cfg.ClientID == "" {
		return errors.New("no Client ID: run `spot login YOUR_CLIENT_ID` (it's on your app's page at developer.spotify.com/dashboard)")
	}
	return nil
}

// newAuthRequest builds the Spotify sign-in link (Authorization Code with
// PKCE, so no client secret is needed).
func newAuthRequest(cfg Config) (authURL, verifier, state string) {
	verifier = randString(64)
	sum := sha256.Sum256([]byte(verifier))
	state = randString(16)
	authURL = accountsBase + "/authorize?" + url.Values{
		"response_type":         {"code"},
		"client_id":             {cfg.ClientID},
		"scope":                 {strings.Join(scopes, " ")},
		"redirect_uri":          {cfg.RedirectURI},
		"code_challenge_method": {"S256"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"state":                 {state},
	}.Encode()
	return authURL, verifier, state
}

// finishLogin trades the one-time code for tokens and saves them.
func finishLogin(ctx context.Context, cfg Config, code, verifier string) (string, error) {
	hc := &http.Client{Timeout: 15 * time.Second}
	tr, err := requestToken(ctx, hc, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {cfg.RedirectURI},
		"client_id":     {cfg.ClientID},
		"code_verifier": {verifier},
	})
	if err != nil {
		return "", err
	}
	tok := &Token{
		AccessToken:  tr.AccessToken,
		RefreshToken: tr.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second),
	}
	c := &Client{cfg: cfg, hc: hc, tok: tok}
	var me struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	}
	if err := c.do(ctx, http.MethodGet, "/me", nil, nil, &me); err != nil {
		return "", fmt.Errorf("signed in, but reading your profile failed: %w", err)
	}
	tok.UserID = me.ID
	if err := saveToken(cfg, tok); err != nil {
		return "", err
	}
	name := me.DisplayName
	if name == "" {
		name = me.ID
	}
	return fmt.Sprintf("Logged in to Spotify as %s. Token saved to %s (keep it private).", name, tokenPath(cfg)), nil
}

// A sign-in started with "login start" and waiting for "login finish".
type pendingLogin struct {
	Verifier    string    `json:"verifier"`
	State       string    `json:"state"`
	RedirectURI string    `json:"redirect_uri"`
	Created     time.Time `json:"created"`
}

func pendingPath(cfg Config) string { return filepath.Join(cfg.Dir, "login-pending.json") }

// loginStart is the first half of the two-step login used by bots: it returns
// the link to open and remembers the secret half of the PKCE pair.
func loginStart(cfg Config, clientID string) (string, error) {
	if err := setClientID(&cfg, clientID); err != nil {
		return "", err
	}
	authURL, verifier, state := newAuthRequest(cfg)
	b, _ := json.Marshal(pendingLogin{verifier, state, cfg.RedirectURI, time.Now()})
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(pendingPath(cfg), b, 0o600); err != nil {
		return "", err
	}
	return fmt.Sprintf(`Open this link on your phone and tap Agree:

%s

The next page will fail to load (it points at %s). That's expected. Copy the
whole address from the address bar and send it back to finish signing in.`, authURL, cfg.RedirectURI), nil
}

// loginFinish completes a login started with loginStart, given the address the
// browser was sent to (or just its ?code=...&state=... part).
func loginFinish(ctx context.Context, cfg Config, pasted string) (string, error) {
	b, err := os.ReadFile(pendingPath(cfg))
	if err != nil {
		return "", errors.New("no sign-in is in progress: start one first (`spot login start`)")
	}
	var p pendingLogin
	if err := json.Unmarshal(b, &p); err != nil {
		return "", err
	}
	if time.Since(p.Created) > 30*time.Minute {
		os.Remove(pendingPath(cfg))
		return "", errors.New("that sign-in link expired; start again")
	}
	pasted = strings.TrimSpace(pasted)
	if i := strings.Index(pasted, "?"); i >= 0 {
		pasted = pasted[i+1:]
	}
	q, err := url.ParseQuery(pasted)
	if err != nil {
		return "", errors.New("that isn't the address from the browser; it should contain ?code=")
	}
	res := parseCallback(q, p.State)
	if res.err != nil {
		return "", res.err
	}
	if cfg.ClientID == "" {
		return "", errors.New("no Client ID saved; start the sign-in again with your Client ID")
	}
	cfg.RedirectURI = p.RedirectURI
	msg, err := finishLogin(ctx, cfg, res.code, p.Verifier)
	if err != nil {
		return "", err
	}
	os.Remove(pendingPath(cfg))
	return msg, nil
}

// runLogin handles:
//
//	spot login [CLIENT_ID]            interactive: open link, paste address back here
//	spot login start [CLIENT_ID]      print the link and exit (for bots)
//	spot login finish <ADDRESS>       finish with the address the browser ended on
//
// On a headless VM the browser redirect can't reach spot, which is why the
// address is pasted back instead.
func runLogin(cfg Config, args []string, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if len(args) > 0 && args[0] == "start" {
		msg, err := loginStart(cfg, strings.Join(args[1:], ""))
		if err == nil {
			fmt.Fprintln(out, msg)
		}
		return err
	}
	if len(args) > 0 && args[0] == "finish" {
		if len(args) < 2 {
			return errors.New("usage: spot login finish '<address from the browser>'")
		}
		msg, err := loginFinish(ctx, cfg, strings.Join(args[1:], ""))
		if err == nil {
			fmt.Fprintln(out, msg)
		}
		return err
	}

	if err := setClientID(&cfg, strings.Join(args, "")); err != nil {
		return err
	}
	ru, err := url.Parse(cfg.RedirectURI)
	if err != nil || ru.Host == "" {
		return fmt.Errorf("SPOTIFY_REDIRECT_URI %q is not a valid address", cfg.RedirectURI)
	}
	authURL, verifier, state := newAuthRequest(cfg)

	fmt.Fprintf(out, `1. Open this link in any browser (your phone is fine) and tap Agree:

%s

2. The browser then goes to %s...
   - If you're on this same computer, that's it.
   - Otherwise the page won't load. That's expected: copy the whole address
     from the address bar, paste it here, and press Enter.

`, authURL, cfg.RedirectURI)

	results := make(chan callbackResult, 2)
	send := func(r callbackResult) {
		select {
		case results <- r:
		default:
		}
	}
	if ln, err := net.Listen("tcp", ru.Host); err == nil {
		srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != ru.Path {
				http.NotFound(w, r)
				return
			}
			res := parseCallback(r.URL.Query(), state)
			if res.err != nil {
				fmt.Fprintf(w, "Sign-in failed: %v\n", res.err)
			} else {
				fmt.Fprintln(w, "Spotify sign-in complete. You can close this tab.")
			}
			send(res)
		})}
		go srv.Serve(ln)
		defer srv.Close()
	}
	go func() {
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			u, err := url.Parse(line)
			if err != nil || (u.Query().Get("code") == "" && u.Query().Get("error") == "") {
				fmt.Fprintln(out, "That isn't the address from the browser. Paste the whole thing; it contains ?code=")
				continue
			}
			send(parseCallback(u.Query(), state))
			return
		}
	}()

	var res callbackResult
	select {
	case res = <-results:
	case <-time.After(10 * time.Minute):
		return errors.New("timed out waiting for the sign-in; run `spot login` again")
	}
	if res.err != nil {
		return res.err
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Second) // the user may have taken minutes
	defer cancel2()
	msg, err := finishLogin(ctx2, cfg, res.code, verifier)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, msg)
	fmt.Fprintf(out, "Config: %s\n", filepath.Join(cfg.Dir, "config"))
	return nil
}
