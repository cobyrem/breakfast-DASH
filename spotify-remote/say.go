package main

// say.go turns plain-English requests ("play some kendrick, skip, add this to
// gym") into spot commands with simple rules, no AI. A bot only has to pass
// the user's words along, which keeps its own work (and cost) to one call.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// parseRequest splits a request into steps and turns each into spot arguments.
func parseRequest(text string) ([][]string, error) {
	// Spotify links contain "?" and "." and case-sensitive IDs: swap them for
	// placeholders before splitting and lowercasing, and put them back after.
	var uris []string
	text = linkTokenRE.ReplaceAllStringFunc(text, func(tok string) string {
		uri := toURI(tok)
		if uri == "" {
			return tok
		}
		uris = append(uris, uri)
		return fmt.Sprintf(" zzuri%dzz ", len(uris)-1)
	})
	var steps [][]string
	for _, chunk := range splitSteps(text) {
		args, err := parseStep(chunk)
		if err != nil {
			return nil, err
		}
		steps = append(steps, args...)
	}
	for _, args := range steps {
		for i, a := range args {
			args[i] = uriPlaceholderRE.ReplaceAllStringFunc(a, func(p string) string {
				n, _ := strconv.Atoi(strings.Trim(p, "zuri"))
				return uris[n]
			})
		}
	}
	if len(steps) == 0 {
		return nil, errors.New("say what to play, e.g. \"play some kendrick\" or \"skip\"")
	}
	if len(steps) > 12 {
		return nil, errors.New("that's too many steps at once; try fewer")
	}
	return steps, nil
}

var (
	linkTokenRE      = regexp.MustCompile(`https?://\S+|spotify:[A-Za-z0-9:]+`)
	uriPlaceholderRE = regexp.MustCompile(`zzuri\d+zz`)
	abbrevRE         = regexp.MustCompile(`(?i)\b(mr|mrs|ms|dr|st|jr|sr|vs|vol|feat|ft)\.`)
	sentenceRE       = regexp.MustCompile(`[!?;]+|\.(?:\s+|$)|\s+(?:and\s+)?then\s+|,\s*then\s+`)
	softSplitRE      = regexp.MustCompile(`,\s*(?:and\s+)?|\s+and\s+`)
	// Words that start a new command. A comma or "and" splits only before one of these,
	// so "play simon and garfunkel" stays one request.
	commandStartRE = regexp.MustCompile(`^(?:play|pause|stop|resume|unpause|skip|next|previous|prev|go back|back|what|what's|whats|who|queue|add|like|unlike|save|remove|delete|turn|shuffle|repeat|volume|louder|quieter|make|create|switch|move|show|list|set|put)\b`)
)

func splitSteps(text string) []string {
	text = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`).Replace(text)
	text = abbrevRE.ReplaceAllString(text, "$1")
	var out []string
	for _, sentence := range sentenceRE.Split(text, -1) {
		parts := softSplitRE.Split(sentence, -1)
		seps := softSplitRE.FindAllString(sentence, -1)
		cur := parts[0]
		for i := 1; i < len(parts); i++ {
			right := strings.ToLower(clean(parts[i]))
			// "play thank u, next" is one song, not "play" then "skip"
			titleEnd := right == "next" && strings.HasPrefix(strings.ToLower(clean(cur)), "play ")
			if commandStartRE.MatchString(right) && !titleEnd {
				out = append(out, cur)
				cur = parts[i]
			} else {
				cur += seps[i-1] + parts[i]
			}
		}
		out = append(out, cur)
	}
	var steps []string
	for _, s := range out {
		if s = clean(s); s != "" {
			steps = append(steps, s)
		}
	}
	return steps
}

var (
	leadFillerRE  = regexp.MustCompile(`(?i)^(?:hey grok|hey|hi|ok|okay|yo|please|can you|could you|would you|will you|i want to|i wanna|i'd like to|let's|lets|go ahead and|now|and|also|just)(?:[\s,]+|$)`)
	trailFillerRE = regexp.MustCompile(`(?i)[\s,]+(?:please|for me|on spotify|now|thanks|thank you|right now)$`)
)

// clean lowercases and strips filler words and punctuation around a step.
func clean(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for {
		before := s
		s = strings.Trim(s, ` ,."'!?`)
		s = leadFillerRE.ReplaceAllString(s, "")
		s = trailFillerRE.ReplaceAllString(s, "")
		if s == before {
			return strings.Join(strings.Fields(s), " ")
		}
	}
}

type rule struct {
	re   *regexp.Regexp
	args func(m []string) [][]string
}

func one(args ...string) func([]string) [][]string {
	return func([]string) [][]string { return [][]string{args} }
}

func r(pattern string, args func(m []string) [][]string) rule {
	return rule{regexp.MustCompile(`^(?:` + pattern + `)$`), args}
}

const (
	thisSong = `(?:this|it|that|this song|this track|that song|the song|this one)`
	plWord   = `(?:\s+playlist)?`
	device   = `(?:\s+(?:speaker|device))?`
	// Spotify's DJ: "dj", "my dj", "the ai dj", "spotify dj", "dj x"
	dj = `(?:(?:my|the|spotify|spotify's|spotifys) )?(?:ai )?dj(?: x)?`
)

var numberWords = map[string]int{"once": 1, "one": 1, "a": 1, "twice": 2, "two": 2, "2": 2, "three": 3, "thrice": 3, "3": 3, "four": 4, "4": 4, "five": 5, "5": 5}

// Rules are tried in order; the first match wins.
var rules = []rule{
	// Pause / resume
	r(`(?:pause|stop)(?: it| the music| music| playing| spotify| this| the song)?|shut up|be quiet`, one("pause")),
	r(`play|resume|unpause|continue|keep playing|start (?:playing|the music|music)|play (?:it|music|the music|spotify)(?: again)?|unmute`, one("play")),

	// Skipping
	r(`(?:skip|next)(?: it| this| this one| this song| song| track| the song| one)?|(?:skip to |go to |play )?(?:the )?next (?:song|track|one)|skip (?:to )?(?:the )?next(?: song| track)?`, one("next")),
	r(`skip (once|one|a|twice|two|three|thrice|four|five|[2-5])(?: times| songs| tracks)?|skip (one|a|two|three|four|five|[2-5]) (?:songs?|tracks?)`, func(m []string) [][]string {
		n := numberWords[m[1]+m[2]]
		steps := make([][]string, n)
		for i := range steps {
			steps[i] = []string{"next"}
		}
		return steps
	}),
	r(`go back|back|previous|prev|rewind|go back (?:a|one) (?:song|track)|(?:play )?(?:the )?(?:previous|last) (?:song|track|one)(?: again)?|play that again|replay(?: that| it)?`, one("prev")),

	// What's playing / queue
	r(`what(?:'s| is)? ?(?:up )?next|what(?:'s| is)? (?:in )?(?:the |my )?queue|show(?: me)? (?:the |my )?queue|queue`, one("queue")),
	r(`(?:what|whats|what's|what is)(?: song)?(?: is)?(?: this| that| playing| on)?(?: song)?(?: playing)?(?: right now)?|what am i listening to|who(?:'s| is)? (?:this|singing|singing this|playing)|who sings this|(?:what's |whats )?now playing|playing|status|name (?:this|that) song|what(?:'s| is) (?:this|that|the)(?: song)?(?: called| name)|what(?:'s| is) the name of (?:this|that)(?: song)?`, one("status")),
	r(`what did i (?:just )?(?:listen|listened) to|(?:recently|recent) played|recent`, one("recent")),

	// Shuffle / repeat
	r(`(?:turn |put |set |switch )?shuffle (on|off)|(?:turn|switch|put) (on|off) shuffle`, func(m []string) [][]string { return [][]string{{"shuffle", m[1] + m[2]}} }),
	r(`stop shuffling|(?:no|don't|dont) shuffle|unshuffle`, one("shuffle", "off")),
	r(`shuffle(?: it| this| mode)?`, one("shuffle")),
	r(`(?:repeat|loop)(?: on)? (?:this|this song|the song|this track|it|one|the track)|(?:put |set )?(?:this|it) on repeat`, one("repeat", "track")),
	r(`(?:repeat|loop) (?:the |this )?(?:playlist|album|all)|(?:turn |put |set )?repeat (?:on|all)|turn on repeat`, one("repeat", "all")),
	r(`(?:turn |put |set )?repeat off|turn off repeat|stop (?:repeating|looping)|(?:no|don't|dont) repeat`, one("repeat", "off")),
	r(`repeat(?: mode)?`, one("repeat")),

	// Volume
	r(`(?:set |turn )?(?:the )?volume (?:to |at )?(\d{1,3})(?:%| percent)?|turn (?:it|the volume|the music) to (\d{1,3})(?:%| percent)?`, func(m []string) [][]string { return [][]string{{"volume", m[1] + m[2]}} }),
	r(`(?:(?:turn )?(?:it |the volume |volume |the music |music )?up|volume up|louder|crank it)(?: a bit| a little| a little bit| some| more)?`, one("volume", "up")),
	r(`(?:(?:turn )?(?:it |the volume |volume |the music |music )?down|volume down|quieter|softer|lower(?: it| the volume)?)(?: a bit| a little| a little bit| some| more)?`, one("volume", "down")),

	// Liked songs
	r(`(?:like|save|heart|love)(?: `+thisSong+`)?|i (?:like|love) `+thisSong+`|add `+thisSong+` to (?:my )?(?:liked|likes|liked songs|favorites|favourites)`, one("like")),
	r(`(?:unlike|unsave|unheart|dislike)(?: `+thisSong+`)?|remove `+thisSong+` from (?:my )?(?:liked|likes|liked songs|favorites|favourites)`, one("unlike")),

	// Queue
	r(`(?:add|put) `+thisSong+` (?:to|in|on) (?:the |my )?queue`, nil), // can't queue what's already playing
	r(`(?:add|put|queue up|queue|line up) (?:the song )?(.+?) (?:to|in|on|into) (?:the |my )?queue|(?:queue up|queue|line up) (?:the song )?(.+)|play ([^,]+?) next`, func(m []string) [][]string { return [][]string{{"add", m[1] + m[2] + m[3]}} }),

	// Playlists
	r(`(?:add|put|save) `+thisSong+` (?:to|in|into|on) (?:my |the )?(.+?)`+plWord, func(m []string) [][]string { return [][]string{{"addto", m[1], "--"}} }),
	r(`(?:add|put) (.+?) (?:to|in|into|on) (?:my |the )?(.+?) playlist`, func(m []string) [][]string { return [][]string{{"addto", m[2], "--", m[1]}} }),
	r(`(?:remove|delete|take) `+thisSong+`(?: out)? (?:from|of|off) (?:my |the )?(.+?)`+plWord, func(m []string) [][]string { return [][]string{{"removefrom", m[1], "--"}} }),
	r(`(?:make|create|start)(?: me)? (?:a )?(?:new )?playlist(?: called| named| titled)? (.+)`, func(m []string) [][]string { return [][]string{{"newplaylist", titleCase(m[1])}} }),
	r(`(?:list|show|what are)(?: me)?(?: all)? my playlists|my playlists`, one("playlists")),
	r(`(?:my )?top (?:songs|tracks)|what are my top (?:songs|tracks)`, one("top", "tracks")),
	r(`(?:my )?top artists|who are my top artists`, one("top", "artists")),

	// Devices
	r(`(?:list |show |what )?devices(?: are there| are on)?|what devices(?: are there)?`, one("devices")),
	r(`(?:(?:move|transfer|send)(?: it| this| the music| music| playback| spotify)?|(?:switch|play|put) (?:it|this|the music|music|playback|spotify)) (?:on|to|over to) (?:the |my )?(.+?)`+device, func(m []string) [][]string { return [][]string{{"transfer", m[1]}} }),

	// Playing things
	r(dj, one("dj")),
	r(`(?:play|put on|listen to|start) (.+?) (?:on shuffle|shuffled|with shuffle(?: on)?|in shuffle mode|on random)|shuffle play (.+)`, func(m []string) [][]string {
		return append([][]string{{"shuffle", "on"}}, playArgs(m[1]+m[2])...)
	}),
	r(`shuffle (?:my )?(.+)`, func(m []string) [][]string { return append([][]string{{"shuffle", "on"}}, playArgs(m[1])...) }),
	r(`(?:play|put on|listen to|start|switch to|throw on|hear|let me hear|blast|bump) (.+)`, func(m []string) [][]string { return playArgs(m[1]) }),
}

var playRules = []rule{
	r(`(?:the |my )?(.+?) (?:speaker|device|tv)`, func(m []string) [][]string { return [][]string{{"transfer", m[1]}} }),
	r(dj, one("dj")),
	r(`(?:my )?(?:liked|likes|liked songs|liked music|favorites|favourites|favorite songs|saved songs|library)`, one("liked")),
	r(`(?:the )?(?:album|record) (.+)|(?:the )?(?:new |latest |newest )?(.+?) (?:album|record)`, func(m []string) [][]string { return [][]string{{"album", m[1] + m[2]}} }),
	r(`(?:my |the )?playlist (.+)|(?:my |the )?(.+?) playlist`, func(m []string) [][]string { return [][]string{{"playlist", m[1] + m[2]}} }),
	r(`(?:the )?(?:latest |newest |new |next |last |most recent )?episode (?:of|from) (.+?)(?: podcast)?|(?:the )?podcast (.+)|(.+?) podcast`, func(m []string) [][]string { return [][]string{{"podcast", m[1] + m[2] + m[3]}} }),
	r(`(?:the )?audiobook (.+)|(.+?) audiobook`, func(m []string) [][]string { return [][]string{{"audiobook", m[1] + m[2]}} }),
	r(`(?:something by|songs by|music by|stuff by|anything by|more by|the artist|artist) (.+)`, func(m []string) [][]string { return [][]string{{"artist", m[1]}} }),
	r(`(?:some|something|more) (.+?)(?: music| songs| tunes)?`, func(m []string) [][]string { return [][]string{{"some", m[1]}} }),
	r(`(?:the )?(?:song|track) (.+)`, func(m []string) [][]string { return [][]string{{"song", m[1]}} }),
	r(`(.+?) by (.+)`, func(m []string) [][]string { return [][]string{{"songby", m[1], m[2]}} }),
	r(`(.+)`, func(m []string) [][]string { return [][]string{{"play", m[1]}} }), // song or artist, decided by search
}

func playArgs(what string) [][]string {
	what = strings.TrimSpace(what)
	for _, pr := range playRules {
		if m := pr.re.FindStringSubmatch(what); m != nil {
			return pr.args(m)
		}
	}
	return nil
}

func parseStep(s string) ([][]string, error) {
	if s == "" {
		return nil, nil
	}
	if uriPlaceholderRE.MatchString(s) && uriPlaceholderRE.FindString(s) == s {
		return [][]string{{"play", s}}, nil
	}
	for _, rl := range rules {
		m := rl.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		if rl.args == nil {
			return nil, errors.New("the song that's playing can't be queued again; say which song to queue")
		}
		return rl.args(m), nil
	}
	// "skip this, it sucks": try the part before a comma on its own.
	if i := strings.Index(s, ","); i > 0 {
		return parseStep(clean(s[:i]))
	}
	return nil, fmt.Errorf("Didn't understand %q.", s)
}

// cmdSay runs a plain-English request, step by step.
// With quiet set, actions reply only "ok"; questions (what's playing, what's
// next, ...) and errors still get answers.
func (c *Client) cmdSay(ctx context.Context, text string, quiet bool, out io.Writer) error {
	steps, err := parseRequest(text)
	if err != nil {
		return err
	}
	changed := false // did an earlier step change the song?
	var replies []string
	for _, args := range steps {
		if args[0] == "status" || args[0] == "queue" || args[0] == "like" || args[0] == "unlike" || args[0] == "addto" || args[0] == "removefrom" {
			if changed { // give Spotify a moment to catch up with the change
				select {
				case <-time.After(800 * time.Millisecond):
				case <-ctx.Done():
					return ctx.Err()
				}
				changed = false
			}
		}
		var buf strings.Builder
		err := c.run(ctx, args, &buf)
		if !quiet || answers[args[0]] {
			replies = append(replies, brief(buf.String()))
		}
		if err != nil {
			fmt.Fprintln(out, strings.Join(nonEmpty(replies), " "))
			return err
		}
		switch args[0] {
		case "next", "prev", "play", "song", "artist", "album", "playlist", "liked", "dj", "podcast", "episode", "audiobook", "transfer":
			changed = true
		}
	}
	reply := strings.Join(nonEmpty(replies), " ")
	if reply == "" {
		reply = "ok"
	}
	fmt.Fprintln(out, reply)
	return nil
}

// Commands whose output is the point (they answer a question).
var answers = map[string]bool{
	"status": true, "queue": true, "recent": true, "devices": true, "playlists": true,
	"top": true, "following": true, "albums": true, "shows": true, "search": true,
}

// Short replies: the bot reads them back, and they stay in its chat history,
// which it re-reads on every later message.
var briefRules = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`^Skipped to the next track\.$`), "Skipped."},
	{regexp.MustCompile(`^Went back to the previous track\.$`), "Back."},
	{regexp.MustCompile(`^(Playing|Paused) (.+) on .+ \(\d+:\d\d of \d+:\d\d\)\. Shuffle .+$`), "$1 $2."},
	{regexp.MustCompile(`^Added .+ to the queue\.$`), "Queued."},
	{regexp.MustCompile(`^Added .+ to your Liked Songs\.$`), "Liked."},
	{regexp.MustCompile(`^Removed .+ from your Liked Songs\.$`), "Unliked."},
	{regexp.MustCompile(`^Added .+ to (".+")\.$`), "Added to $1."},
	{regexp.MustCompile(`^Removed .+ from (".+")\.$`), "Removed from $1."},
}

func brief(text string) string {
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		for _, br := range briefRules {
			if br.re.MatchString(line) {
				line = br.re.ReplaceAllString(line, br.with)
				break
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, " ")
}

func nonEmpty(xs []string) []string {
	var out []string
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			out = append(out, x)
		}
	}
	return out
}

func titleCase(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// describeSteps shows how a request was understood (for `spot say --dry-run`).
func describeSteps(steps [][]string) string {
	var b strings.Builder
	for i, s := range steps {
		quoted := make([]string, len(s))
		for j, a := range s {
			if strings.ContainsAny(a, " ") || a == "" {
				a = strconv.Quote(a)
			}
			quoted[j] = a
		}
		fmt.Fprintf(&b, "%d. spot %s\n", i+1, strings.Join(quoted, " "))
	}
	return b.String()
}
