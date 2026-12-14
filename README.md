<p align="center"><img src="assets/icon.svg" width="96" alt="postr"></p>

# postr

Schedule and manage YouTube uploads from the terminal. Point it at a folder of clips, pick a cadence, and it uploads everything with titles, descriptions and tags, each one set to go public at its slot. YouTube does the publishing, so your laptop can be asleep.

Single Go binary, standard library only. YouTube only for now. LinkedIn and Instagram are next.

## Install

```sh
go install github.com/nkapila6/postr/cmd/postr@latest
```

Or grab a binary from Releases.

## Setup (once)

1. In Google Cloud Console, create a project and enable **YouTube Data API v3**.
2. Create an OAuth client of type **Desktop app** and download the JSON.
3. On the consent screen, add your Google account as a test user.
4. Save the JSON as `~/.config/yt/client_secret.json` (or set `POSTR_YOUTUBE_CLIENT_ID` / `POSTR_YOUTUBE_CLIENT_SECRET`).

Then log in each channel you want to post to. Brand Account channels all hang off one Google login, and Google asks which one you mean:

```sh
postr auth youtube --account personal
postr auth youtube --account work
postr yt accounts
```

Set `POSTR_NO_BROWSER=1` if you'd rather click the printed link than have a browser pop open.

## The menu

Run `postr` with no arguments (or `postr tui`) for an arrow-key menu. From there you can:

- schedule the folder you're in
- upload one video
- browse your videos, then edit, reschedule, publish, delete, caption, thumbnail, playlist or reply to comments
- see stats and playlists
- switch channel

## Scheduling a folder

```sh
cd ep04
postr yt schedule --dry-run                       # see the plan
postr yt schedule --start "tomorrow 18:00" --every 12h -a work
```

postr finds the videos in the folder (or in `reels/`, `shorts/` or `videos/` under it) and reads their metadata from the first one of these it finds:

**upload.md**, one section per file:

```md
### clip-1.mp4

**Title:** Prompt engineering doesn't matter anymore #shorts

**Description:**
Two lines about the clip.

#AI #ClaudeCode
```

The hashtags on the last line become tags, or add a `**Tags:** a, b` line. If a section has `**YouTube**` and `**Instagram**` blocks, only the YouTube one is used.

**postr.json**:

```json
[
  {"file": "clip-1.mp4", "title": "...", "description": "...", "tags": ["ai"],
   "privacy": "public", "thumbnail": "clip-1.jpg", "captions": "clip-1.srt", "playlist": "PL..."}
]
```

**Neither**: titles come from the file names.

Each video that goes up is written to `postr-<account>.json` in the folder. Run it again and it only picks up the rest, so a dropped connection halfway costs nothing, and the same folder can go to a second channel.

Times accept `now`, `18:00`, `tomorrow 9am` or `2026-12-20 18:00`. Gaps accept `90m`, `12h` or `2d`.

## Everything else

```sh
postr yt upload clip.mp4 --title "..." --tags a,b --at "tomorrow 18:00"
postr yt list --scheduled            # or --shorts, --privacy unlisted
postr yt show VIDEO                  # an id or any youtube link
postr yt edit VIDEO --title "..." --tags a,b
postr yt publish VIDEO               # public now; --at WHEN to reschedule
postr yt delete VIDEO                # makes you type the title
postr yt stats [VIDEO]
postr yt captions VIDEO subs.srt
postr yt thumbnail VIDEO thumb.jpg
postr yt comments VIDEO
postr yt reply COMMENT_ID "thanks!"
postr yt playlists | playlist-create TITLE | playlist-add PLAYLIST VIDEO
```

`postr help` has the full list. Add `-a NAME` to any `yt` command when you have more than one channel, or set `POSTR_YT_ACCOUNT`.

## Quota

The API gives you 10,000 units a day. An upload costs about 100, captions 400, and reads 1 each. Twenty Shorts in one go fits easily, but captions on all of them won't. If you hit the limit, postr says so; rerun the next day and it carries on where it stopped.

## Notes

- Shorts are just vertical videos of 3 minutes or less. YouTube decides, so there's nothing to flag.
- Custom thumbnails need a phone-verified channel.
- Tokens are stored in `~/Library/Application Support/postr/` (`$POSTR_HOME` to move it), mode 0600.
- `postr post`, `postr queue` and `postr daemon` are the JSON-spec queue that cross-posting will build on. For YouTube alone you don't need them.
