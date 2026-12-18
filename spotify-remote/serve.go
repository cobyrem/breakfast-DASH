package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// runServe keeps one Client (and its open connection to Spotify) alive, so a
// bot gets replies without starting a process or a new TLS connection.
//
//	POST /run  {"args": ["song", "hey jude"]}   or   {"command": "song \"hey jude\""}
//	-> 200 {"ok": true,  "text": "Playing \"Hey Jude\" by The Beatles."}
//	-> 400 {"ok": false, "text": "couldn't find a song matching ..."}
func runServe(cfg Config, args []string) error {
	addr := "127.0.0.1:8787"
	if len(args) > 0 {
		addr = args[0]
	}
	if v := os.Getenv("SPOT_ADDR"); v != "" && len(args) == 0 {
		addr = v
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("address %q should look like 127.0.0.1:8787", addr)
	}
	if ip := net.ParseIP(host); !(host == "localhost" || (ip != nil && ip.IsLoopback())) && cfg.ServeToken == "" {
		return errors.New("refusing to listen beyond this machine without SPOT_SERVE_TOKEN set (anyone who can reach it could control your Spotify)")
	}
	c, err := newClient(cfg)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: addr, Handler: serveMux(c, cfg.ServeToken), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("spot is listening on http://%s (POST /run)", addr)
	return srv.ListenAndServe()
}

func serveMux(c *Client, secret string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/run", func(w http.ResponseWriter, r *http.Request) {
		reply := func(status int, ok bool, text string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]any{"ok": ok, "text": strings.TrimSpace(text)})
		}
		if secret != "" {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
				reply(http.StatusUnauthorized, false, "missing or wrong Authorization: Bearer token")
				return
			}
		}
		if r.Method != http.MethodPost {
			reply(http.StatusMethodNotAllowed, false, "use POST with a JSON body like {\"args\": [\"next\"]}")
			return
		}
		var body struct {
			Args    []string `json:"args"`
			Command string   `json:"command"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
			reply(http.StatusBadRequest, false, "body must be JSON like {\"args\": [\"next\"]}")
			return
		}
		args := body.Args
		if len(args) == 0 && body.Command != "" {
			args = splitArgs(body.Command)
		}
		if len(args) > 0 && args[0] == "spot" {
			args = args[1:]
		}
		if len(args) == 0 {
			reply(http.StatusBadRequest, false, "no command given")
			return
		}
		if a := strings.ToLower(args[0]); a == "login" || a == "serve" {
			reply(http.StatusBadRequest, false, a+" can only be run from a terminal")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		var out bytes.Buffer
		start := time.Now()
		err := c.run(ctx, args, &out)
		log.Printf("%q took %v (err=%v)", args, time.Since(start).Round(time.Millisecond), err)
		if err != nil {
			reply(http.StatusBadRequest, false, err.Error())
			return
		}
		reply(http.StatusOK, true, out.String())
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
