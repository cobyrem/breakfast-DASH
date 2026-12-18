# Cheapest setup: home server + Tailscale + Grok Bot as a pass-through

```
You -> Grok Bot -> one "spotify" tool call with your exact words
    -> spot on Grok's computer -> HTTPS (Tailscale Funnel) -> spot serve at home
    -> Spotify -> your iPhone
```

Grok doesn't work out what you meant. Your home server does, with simple rules
and no AI (`spot say`). Grok's job shrinks to one tool call and reading back
the answer, however many steps the request has.

**What it saves:** "play some Kendrick, turn repeat off, skip, what's playing,
add it to gym, queue Levitating" used to make Grok run about 7 times (once per
tool call, plus the reply). Now it runs about twice. Grok still runs once per
message you send, so you also get these savings:
- **Start a new Grok chat for each drive.** Grok re-reads the whole conversation every time.
- **Remove the old 7-tool `spotify` MCP server**, if you added it. Every tool's
  description is sent with every message.
- Use the tiny skill in [`SKILL-LITE.md`](SKILL-LITE.md) instead of `SKILL.md`.

## A. At home (the machine that stays on)

Any always-on Linux, macOS or Windows machine works (a mini PC, a Raspberry Pi,
an old laptop).

1. **Install spot** (needs `git`; Go is downloaded automatically if missing):
   ```bash
   git clone --depth 1 -b claude/modest-gauss-d9eaw7 https://github.com/cobyrem/breakfast-DASH.git
   breakfast-DASH/spotify-remote/install.sh          # installs ~/.local/bin/spot
   ```
2. **Log in to Spotify** (Client ID from developer.spotify.com/dashboard; see the
   README for creating the app):
   ```bash
   spot login YOUR_CLIENT_ID
   ```
   A browser on this same machine finishes the login on its own.
3. **Start the server:**
   ```bash
   spot serve
   ```
   The first time, it prints an **access token** and saves it. Copy it; Grok needs it.
   Every request must carry this token, so nobody else can control your Spotify.
4. **Keep it running.** On Linux use a systemd service; on a Mac use a login item. Example
   `/etc/systemd/system/spot.service`:
   ```ini
   [Unit]
   Description=spot Spotify remote
   After=network-online.target

   [Service]
   User=YOUR_USER
   ExecStart=/home/YOUR_USER/.local/bin/spot serve
   Restart=always

   [Install]
   WantedBy=multi-user.target
   ```
   Then run `sudo systemctl enable --now spot`.
5. **Give it an HTTPS address with Tailscale Funnel.** Install Tailscale
   (tailscale.com/download), sign in, then run:
   ```bash
   tailscale funnel --bg 8787
   ```
   The first time, it may print a link to turn Funnel on for your account; open it and
   allow it. It then prints your address, like `https://homebox.tail1234.ts.net`.
   `--bg` keeps it on across restarts; turn it off with `tailscale funnel --bg 8787 off`.
6. **Test it from anywhere** (your phone's data connection works):
   ```bash
   curl -s https://homebox.tail1234.ts.net/say \
     -H "Authorization: Bearer YOUR_TOKEN" \
     -d '{"text":"what'\''s playing"}'
   ```

Funnel makes the address reachable from the internet, which is what lets Grok's
cloud computer reach it with nothing extra installed. The token is what
protects it. If you'd rather keep the server off the internet entirely, Grok's
computer would have to join your tailnet instead. That depends on what Grok
Bot's computer allows, so ask if you want to try it.

## B. On Grok Bot (one message)

Send Grok Bot this, with your address and token filled in:

> Set up my Spotify remote:
> 1. Run `git clone --depth 1 -b claude/modest-gauss-d9eaw7 https://github.com/cobyrem/breakfast-DASH.git ~/breakfast-DASH && ~/breakfast-DASH/spotify-remote/install.sh`
> 2. Create `~/.config/spot/config` (permissions 600) containing:
>    `SPOT_REMOTE_URL=https://homebox.tail1234.ts.net`
>    `SPOT_SERVE_TOKEN=YOUR_TOKEN`
> 3. Test it: `~/.local/bin/spot say "what's playing"`
> 4. If there's already an MCP server named spotify, remove it. Add a custom stdio MCP
>    server named `spotify` with command `<absolute path to ~/.local/bin/spot>` and args `mcp --simple`.
> 5. Save this as a skill named spotify: "For any music or Spotify request, call the
>    spotify tool once with my exact words. Reply with its text only. No follow-up questions."

After that, every music request is a single `spotify` tool call carrying your words.

## What it understands

Several steps in one go work: separate them with "then", a comma, "and" or a new
sentence. To see how a request will be understood without playing anything:
`spot say --dry-run "your request"`.

| Kind | Examples |
|---|---|
| Controls | pause, stop, play, resume, skip, next song, skip twice, go back, last song |
| What's on | what's playing, what song is this, who sings this, what's next, what did I just listen to |
| Modes | shuffle on/off, repeat this song, repeat the playlist, turn repeat off |
| Volume | turn it up, quieter, volume 40 |
| Play | play kendrick lamar, play some drake, play some lofi, play something chill, play humble by kendrick lamar, play the song hey jude, play my road trip playlist, play the album rumours, play the new sza album, play my liked songs, play the huberman lab podcast, play the latest episode of the daily, play the audiobook project hail mary, shuffle my gym playlist, play my liked songs on shuffle, a Spotify link |
| Queue | queue up levitating, add levitating to the queue, play blinding lights next |
| Library | like this, save this, unlike it, add this to gym, add levitating to my gym playlist, remove this from gym, make a playlist called summer drives, list my playlists |
| Devices | move it to the kitchen speaker, what devices are there |

"Play X" on its own plays the artist if X is exactly an artist's name, and
otherwise the best-matching song. "Play some X" plays the artist (some drake) or
a playlist for a mood or genre (some lofi, something chill).

If something isn't understood, the reply says so and gives examples. Grok
reads that back instead of guessing. Tell me the phrases that fail and I'll add
them.
