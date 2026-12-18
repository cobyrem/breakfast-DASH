---
name: spotify-car-remote
description: Control the user's Spotify (playing on their iPhone, often in the car) by voice or chat. Play, pause, skip, previous, shuffle, repeat, volume, play songs/artists/albums/playlists/liked songs/DJ/podcasts/audiobooks, queue, search, like songs, edit playlists, switch devices. Use whenever the user asks for music, a podcast or playback control.
---

# Spotify car remote

(Using a home server? Use the much shorter SKILL-LITE.md instead; see HOME-SERVER.md.)

The `spot` program on this computer controls the Spotify app on the user's iPhone
through Spotify's official Web API. Audio plays on the phone; `spot` is only the
remote control.

## One-time setup (do these steps for the user)

1. Install `spot` on this computer:
   ```bash
   git clone --depth 1 -b claude/modest-gauss-d9eaw7 https://github.com/cobyrem/breakfast-DASH.git ~/breakfast-DASH
   ~/breakfast-DASH/spotify-remote/install.sh
   ```
   This puts the program at `~/.local/bin/spot`. Run `echo $HOME` to get the
   absolute path for the next step.
2. Add a **custom MCP server** (stdio) named `spotify`:
   - command: the absolute path to `spot`, e.g. `/home/<user>/.local/bin/spot`
   - args: `mcp`
   - no environment variables or secrets needed.
   It provides 7 tools: `spotify_control`, `spotify_play`, `spotify_add_to_queue`,
   `spotify_search`, `spotify_library`, `spotify_transfer`, `spotify_login`.
3. Connect the user's Spotify account:
   - Ask the user for their Spotify app **Client ID** (they create the app at
     developer.spotify.com/dashboard with Redirect URI `http://127.0.0.1:8888/callback`
     and **Web API** ticked). The Client ID is not a secret.
   - Call `spotify_login` with `step=start` and `client_id`. Send the user the link it returns.
   - The user opens it on their phone and taps **Agree**. The next page fails to load;
     that's expected. They copy that page's address and send it to you.
   - Call `spotify_login` with `step=finish` and `redirected_address` set to that address.
4. Test: ask the user to open Spotify on their phone, then call
   `spotify_control` with `action=devices`, then `action=status`.

If MCP servers can't be added, run the same commands in the shell instead:
`spot login start <CLIENT_ID>`, `spot login finish '<address>'`, then
`spot next`, `spot playlist road trip`, and so on (`spot help` lists them all).

## Using it

The user is usually driving. Reply in one short sentence, normally just the
tool's text. Don't ask follow-up questions for simple requests; make the likeliest call.

| User says | Call |
|---|---|
| play / resume / pause / stop | `spotify_control` action `play` / `pause` |
| next, skip / go back, last song | `spotify_control` action `next` / `previous` |
| what's playing? / what's next? | `spotify_control` action `status` / `queue` |
| shuffle on/off, repeat this song / repeat off | `spotify_control` `shuffle_on`, `shuffle_off`, `repeat_track`, `repeat_all`, `repeat_off` |
| louder / quieter / volume 40 | `spotify_control` `volume_up`, `volume_down`, `set_volume` + `volume` |
| play Mr. Brightside | `spotify_play` what `song`, query `mr brightside` |
| play some Drake | `spotify_play` what `artist` |
| play the album Rumours | `spotify_play` what `album` |
| play my road trip playlist | `spotify_play` what `playlist`, query `road trip` |
| play my liked songs | `spotify_play` what `liked_songs` |
| play my DJ / DJ | `spotify_play` what `dj` |
| play Discover Weekly / Release Radar | `spotify_play` what `playlist`, query `discover weekly` (works once set up, see below) |
| play the Huberman podcast / the latest episode of X / the audiobook X | `spotify_play` what `podcast` / `episode` / `audiobook` |
| queue up Levitating | `spotify_add_to_queue` song `levitating` |
| like this song / unlike it | `spotify_library` action `like` / `unlike` |
| add this to Road Trip / remove this from Gym | `spotify_library` `add_to_playlist` / `remove_from_playlist` with `playlist` |
| make a playlist called Summer | `spotify_library` `create_playlist` with `name` |
| play it on the kitchen speaker | `spotify_transfer` device `kitchen` |

When it's unclear whether a name is a song or an artist, use `song` unless it's
obviously an artist name on its own ("play Taylor Swift" means the artist).

## Limits to explain if asked

- **"No Spotify device is online"**: iOS put Spotify to sleep. Ask the user to
  open Spotify on the phone, then retry once.
- **Volume** usually can't be changed remotely on an iPhone; tell them to use the
  phone or car buttons.
- **Discover Weekly, Release Radar, Daily Mix** can't be found by search, and
  their IDs differ for every account. If one isn't found, ask the user for its
  link (in the Spotify app: open the playlist, tap ⋯, then Share, then Copy link)
  and add a line to `~/.config/spot/config`, e.g.
  `PLAYLIST_DISCOVER_WEEKLY=https://open.spotify.com/playlist/...`.
  Don't print or change the file's other lines.
- **DJ** starts on the iPhone (it may not on a computer).
- **Not available** through Spotify's API: "radio" or "songs like this",
  recommendations, lyrics.
- Needs **Spotify Premium**.
- The login is saved in `~/.config/spot/token.json` on this computer. Don't
  print it or share it. If this bot is shared with a team, everyone on it can
  control this Spotify account.
