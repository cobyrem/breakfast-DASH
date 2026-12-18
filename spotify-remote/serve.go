package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// runServe keeps one Client (and its open connection to Spotify) alive and
// answers HTTP requests. Run it on your home server and point Grok Bot at it.
//
//	POST /say  {"text": "play some kendrick, then skip"}     plain English
//	POST /run  {"args": ["song", "hey jude"]}               exact commands
//	-> 200 {"ok": true,  "text": "Playing \"Hey Jude\" by The Beatles."}
//	-> 400 {"ok": false, "text": "couldn't find a song matching ..."}
//
// Every request needs "Authorization: Bearer <SPOT_SERVE_TOKEN>". If no token
// is configured, one is generated and saved on first start.
func runServe(cfg Config, args []string) error {
	addr := "127.0.0.1:8787"
	if v := os.Getenv("SPOT_ADDR"); v != "" {
		addr = v
	}
	if len(args) > 0 {
		addr = args[0]
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return fmt.Errorf("address %q should look like 127.0.0.1:8787", addr)
	}
	c, err := newClient(cfg)
	if err != nil {
		return err
	}
	if cfg.ServeToken == "" {
		cfg.ServeToken = randString(24)
		if err := saveConfigValue(cfg.Dir, "SPOT_SERVE_TOKEN", cfg.ServeToken); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Created an access token for clients (saved as SPOT_SERVE_TOKEN in %s):\n\n    %s\n\n",
			filepath.Join(cfg.Dir, "config"), cfg.ServeToken)
	}
	srv := &http.Server{Addr: addr, Handler: serveMux(c, cfg.ServeToken), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("spot is listening on http://%s (POST /say, POST /run)", addr)
	return srv.ListenAndServe()
}

func serveMux(c *Client, secret string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	type request struct {
		Text    string   `json:"text"`
		Quiet   bool     `json:"quiet"`
		Args    []string `json:"args"`
		Command string   `json:"command"`
	}
	handle := func(path string, toArgs func(b request) []string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			reply := func(status int, ok bool, text string) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				json.NewEncoder(w).Encode(map[string]any{"ok": ok, "text": strings.TrimSpace(text)})
			}
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if secret == "" || subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
				reply(http.StatusUnauthorized, false, "missing or wrong Authorization: Bearer token")
				return
			}
			if r.Method != http.MethodPost {
				reply(http.StatusMethodNotAllowed, false, "use POST with a JSON body")
				return
			}
			var body request
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
				reply(http.StatusBadRequest, false, "body must be JSON")
				return
			}
			args := toArgs(body)
			if len(args) > 0 && args[0] == "spot" {
				args = args[1:]
			}
			if len(args) == 0 || (args[0] == "say" && strings.TrimSpace(strings.TrimPrefix(strings.Join(args[1:], " "), "--quiet")) == "") {
				reply(http.StatusBadRequest, false, "nothing to do")
				return
			}
			if a := strings.ToLower(args[0]); a == "login" || a == "serve" || a == "mcp" {
				reply(http.StatusBadRequest, false, a+" can only be run from a terminal")
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			defer cancel()
			var out bytes.Buffer
			start := time.Now()
			err := c.run(ctx, args, &out)
			log.Printf("%q took %v (err=%v)", args, time.Since(start).Round(time.Millisecond), err)
			if err != nil {
				reply(http.StatusBadRequest, false, out.String()+"\n"+err.Error())
				return
			}
			reply(http.StatusOK, true, out.String())
		})
	}
	handle("/say", func(b request) []string {
		if b.Quiet {
			return []string{"say", "--quiet", b.Text}
		}
		return []string{"say", b.Text}
	})
	handle("/run", func(b request) []string {
		if len(b.Args) == 0 && b.Command != "" {
			return splitArgs(b.Command)
		}
		return b.Args
	})
	return mux
}

// splitArgs splits a command line on spaces; "double quotes" group words.
// Single quotes are left alone so titles like don't stop believin' work.
func splitArgs(s string) []string {
	var args []string
	var cur strings.Builder
	var quote rune
	inArg := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"':
			quote, inArg = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args
}
