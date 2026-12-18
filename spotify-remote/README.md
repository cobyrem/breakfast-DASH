# spot: voice-controlled Spotify for the car

`spot` is a small Go program that runs on Grok Bot's cloud computer (xAI/SpaceX).
It controls the Spotify app on your iPhone through the official Spotify Web API:

```
You -> Grok Bot -> spot (MCP tools on Grok Bot's computer) -> Spotify's servers -> Spotify app on your iPhone -> car speakers
```

Nothing extra is installed on the phone. Spotify only has to be open on it
(CarPlay or Bluetooth is fine). `spot` is a remote control: it never plays
audio itself.

> **Using a lot of Grok Bot usage?** See [HOME-SERVER.md](HOME-SERVER.md): `spot` runs
> at home and understands plain English itself, so Grok makes one tool call per
> request instead of one per step.

## What you need

- **Spotify Premium.** Playback control needs it, and since 2026 the account
  that owns the developer app needs it too.
- A computer to run `spot`: Grok Bot's cloud computer, or any Linux/macOS/Windows machine.
- Go 1.22+ to build it, or build it elsewhere and copy the single binary over.

## Fastest route: let Grok Bot set itself up

Send Grok Bot this message:

> Read https://github.com/cobyrem/breakfast-DASH/blob/claude/modest-gauss-d9eaw7/spotify-remote/SKILL.md,
> do its one-time setup, and save it as a skill.

It installs `spot`, adds it as a custom MCP server, and walks you through the
Spotify login in chat. All you do is step 1 (create the Spotify app) and
tap **Agree** on your phone. The manual steps follow if you'd rather do it yourself.

## 1. Create the Spotify app (once, about 3 minutes)

1. Go to <https://developer.spotify.com/dashboard> and log in with your Premium account.
2. Click **Create app**.
   - Name/description: anything, e.g. "Car remote".
   - **Redirect URI:** `http://127.0.0.1:8888/callback` (type it exactly; Spotify
     no longer accepts `localhost`, it has to be `127.0.0.1`).
   - **Which API/SDKs:** tick **Web API**.
3. Save, open the app's **Settings** and copy the **Client ID**.
   You do **not** need the Client Secret: `spot` uses the PKCE login, which is
   designed for apps that can't keep a secret.
4. The app owner is allowed automatically. To let someone else use it, add their
   Spotify email under **User Management** (up to 5 people).

### About "bearer tokens" and "personal access tokens"

Spotify has no personal access token. The login gives you two things, which
`spot` stores in `token.json` (readable only by you):

| | What it is | Lifetime |
|---|---|---|
| **Access token** | The "bearer token", sent as `Authorization: Bearer ...` on every request | 1 hour |
| **Refresh token** | Used to get a new access token without logging in again | Long-lived (Spotify may swap it for a new one on refresh; `spot` saves it) |

`spot` refreshes the access token automatically. You log in once.

## 2. Build and log in

```bash
cd spotify-remote
go build -trimpath -ldflags="-s -w" -o spot .
sudo mv spot /usr/local/bin/        # or anywhere on PATH

spot login YOUR_CLIENT_ID
```

`spot login` prints a link. Open it in **any** browser (your phone works) and tap
**Agree**. The browser then goes to `http://127.0.0.1:8888/callback?code=...`:

- On the same machine as `spot`, the login just completes.
- On your phone or another computer the page **won't load. That's expected.**
  Copy the whole address from the address bar, paste it into the terminal, and press Enter.

To build on your laptop for a Linux VM instead:
`GOOS=linux GOARCH=amd64 go build -o spot .` (use `GOARCH=arm64` for ARM VMs).

## 3. Try it

Open Spotify on your iPhone, then on the VM run:

```bash
spot devices                 # your iPhone should be listed
spot playlist road trip
spot pause
spot play
spot next
spot song mr brightside
spot status
```

Optional: if you have several devices, pin the phone so `spot` always picks it
when nothing is playing. Add this line to the config file that `spot login` printed:

```
SPOTIFY_DEVICE=iPhone
```

Optional: Spotify-made playlists (Discover Weekly, Release Radar, Daily Mix) can't
be found by search, and their IDs differ for every account. Give them names in the
same config file, one line each, with the link from the app (⋯ → Share → Copy link):

```
PLAYLIST_DISCOVER_WEEKLY=https://open.spotify.com/playlist/...
PLAYLIST_RELEASE_RADAR=https://open.spotify.com/playlist/...
```

Then "play discover weekly" or "play my release radar playlist" plays them. The
name is the part after `PLAYLIST_`, with underscores read as spaces. If
`spot serve` is running, restart it so it picks up the new line.
Spotify's DJ needs no setup: "play my dj" or `spot dj`.

## 4. Hook it up to Grok Bot

**A. As an MCP server (recommended).** Grok Bot supports custom stdio MCP servers.
Ask it to add one named `spotify` with command `/home/<user>/.local/bin/spot`
(the absolute path) and args `mcp`. Grok then gets seven native tools:
`spotify_control`, `spotify_play`, `spotify_add_to_queue`, `spotify_search`,
`spotify_library`, `spotify_transfer`, `spotify_login`. Save
[`SKILL.md`](SKILL.md) as a skill so it knows how to use them for car requests.

You can also log in from chat instead of the terminal: Grok calls
`spotify_login` (start), sends you the link, and you send back the address the
browser ended on. The same two steps work in a shell:
`spot login start CLIENT_ID`, then `spot login finish '<address>'`.

The same `spot mcp` command also works with Claude Desktop, Claude Code, or
any other MCP client.

**B. Shell commands.** If a bot can only run commands, have it run `spot ...`
(see "All commands" below) and read back the one-line reply.

**C. HTTP.** For bots that call web addresses instead: Run `spot serve`, which
stays running and keeps a warm connection to Spotify:

```bash
spot serve                   # listens on 127.0.0.1:8787
curl -s -X POST localhost:8787/run -d '{"args":["playlist","road trip"]}'
# {"ok":true,"text":"Playing \"Road Trip\" (playlist by you)."}
curl -s -X POST localhost:8787/run -d '{"command":"song \"hey jude\""}'
```

Keep it on `127.0.0.1` when the bot is on the same machine. If it is somewhere
else, set a secret first (`SPOT_SERVE_TOKEN=...` in the config), listen with
`spot serve 0.0.0.0:8787`, put HTTPS in front, and send
`Authorization: Bearer <secret>`. `spot` refuses to listen beyond localhost
without the secret.

To keep it running on a Linux VM, use a systemd service (`/etc/systemd/system/spot.service`):

```ini
[Unit]
Description=spot Spotify remote
After=network-online.target

[Service]
User=YOUR_VM_USER
ExecStart=/usr/local/bin/spot serve
Restart=always

[Install]
WantedBy=multi-user.target
```

Then run `sudo systemctl enable --now spot`. Run `spot login` as that same user
so the service finds the token.

## All commands

| Say something like... | Command |
|---|---|
| anything, in plain English | `spot say "play some kendrick, skip, add this to gym"` |
| "what's playing?" | `spot status` |
| "play" / "resume" | `spot play` |
| "pause" | `spot pause` |
| "next" / "skip" | `spot next` |
| "go back" | `spot prev` |
| "shuffle on/off" | `spot shuffle on` / `spot shuffle off` / `spot shuffle` (flip) |
| "repeat this song" / "repeat off" | `spot repeat track` / `all` / `off` |
| "volume 40" / "louder" | `spot volume 40` / `up` / `down` (see iPhone notes) |
| "play Kendrick Lamar" / "play Humble" | `spot play kendrick lamar` (an exact artist name plays the artist, otherwise the best song) |
| "play Hey Jude" | `spot song hey jude` (the album keeps playing after it) |
| "play some Drake" | `spot artist drake` |
| "play the album Rumours" | `spot album rumours` |
| "play my road trip playlist" | `spot playlist road trip` (your playlists first, then public ones) |
| "play my liked songs" | `spot liked` |
| "play my DJ" / "DJ" | `spot dj` (Spotify's AI DJ; iPhone only, see below) |
| "play Discover Weekly" | `spot play discover weekly` (needs a `PLAYLIST_DISCOVER_WEEKLY` line, see step 3) |
| "play the Huberman podcast" | `spot podcast huberman lab` |
| "play the latest Rogan episode" | `spot episode joe rogan` |
| "play Project Hail Mary" | `spot audiobook project hail mary` |
| "queue up Levitating" | `spot add levitating` |
| "what's up next?" | `spot queue` |
| "search for ..." | `spot search --type artist taylor` (track/artist/album/playlist/show/episode/audiobook) |
| "what did I just listen to?" | `spot recent` |
| "like this song" / "unlike" | `spot like` / `spot unlike` |
| "add this to Road Trip" | `spot addto "Road Trip"` (or `spot addto "Road Trip" "song name"`) |
| "remove this from Road Trip" | `spot removefrom "Road Trip"` |
| "make a playlist called Summer" | `spot newplaylist Summer` |
| "list my playlists" | `spot playlists` |
| "my top songs/artists" | `spot top tracks` / `spot top artists` |
| "artists I follow / saved albums / my podcasts" | `spot following` / `spot albums` / `spot shows` |
| "what devices are there?" | `spot devices` |
| "play on the kitchen speaker" | `spot transfer kitchen` |

Any command also accepts a Spotify link or URI, e.g.
`spot play https://open.spotify.com/playlist/...`.

## iPhone notes (read these)

- **Spotify has to be running on the phone.** iOS suspends Spotify some time
  after you pause. Once it's suspended it drops off Spotify's device list and no
  API can wake it. While music is playing (or recently paused) everything works.
  If `spot` says *"No Spotify device is online"*, open Spotify for a second and try again.
- **Volume:** the iPhone usually doesn't let apps change its volume remotely, so
  `spot volume` will tell you to use the phone or car buttons. It works on
  speakers and computers.
- **CarPlay:** works normally. Commands go to the phone, and the car plays it.

## Not possible with Spotify's API (as of Dec 2026)

- **DJ**: there's no official endpoint. DJ's playlist ID is the same for every
  account (`spotify:playlist:37i9dQZF1EYkqdzj48dyYq`), though, and playing it
  starts DJ on the iPhone, which is what `spot dj` does (tested Dec 2026). It did
  nothing on the Mac desktop app. Spotify doesn't document the ID, so it could
  stop working; if "play my dj" breaks, check that first.
- Recommendations, song "radio", related artists: removed for new apps in Nov 2024.
- Spotify-made playlists (Discover Weekly, Release Radar, Daily Mix): search
  can't find them, they aren't in your playlist list, and their contents can't be
  read. You can still *play* them by link: their IDs differ for every account, so
  add each one to the config file as a `PLAYLIST_<NAME>` line (see step 3).
  Discover Weekly and Release Radar keep the same link; a Daily Mix link may change.
- Lyrics, downloading audio, waking a phone that's asleep.

Search returns at most 10 results per request for personal (development) apps.
Spotify changed some library and playlist endpoints in 2026, so `spot` tries the
current form first and falls back to the older one.

## Speed

Each command takes about 2 ms to start; the rest is one or two trips to
Spotify (usually 100–300 ms). `spot mcp` and `spot serve` stay running and
reuse one connection to Spotify, which saves the connection setup on every command. The voice assistant's own thinking time will dominate either way.

## Files

`spot login` prints where these live (on Linux: `~/.config/spot/`):

- `config`: `SPOTIFY_CLIENT_ID=...`, optional `SPOTIFY_DEVICE=...` and `PLAYLIST_<NAME>=<link>` lines, `SPOT_SERVE_TOKEN=...`
- `token.json`: your tokens. Treat it like a password. Delete it and run
  `spot login` again to sign out. To cut off access completely, remove the app at
  <https://www.spotify.com/account/apps/>.

## Development

```bash
go test ./...     # runs every command against a fake Spotify server
```
