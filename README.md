<p align="center"><img src="assets/icon.svg" width="96" alt="postr"></p>

# postr

![Home with the week strip and everything queued](assets/home.png)
![The month calendar](assets/calendar.png)

I cut a podcast into a pile of short clips every week and got tired of uploading each one three times. postr takes a folder of clips and posts them to YouTube, Instagram and LinkedIn on a schedule, with the right text for each. It handles several accounts per platform, so a personal channel, a podcast and a company page can live side by side.

It's one Go binary. The API clients are plain standard library; the terminal app uses Charm's Bubble Tea, Lip Gloss and Huh.

```sh
go install github.com/nkapila6/postr/cmd/postr@latest
```

## How it posts

YouTube has real scheduling, so postr uploads right away as private with a publish time and YouTube does the rest. Instagram and LinkedIn don't, so those posts sit in a local queue and a small background service sends them on time. Turn it on once with `postr daemon install`. It starts at login, catches up on anything missed while the laptop slept, and sends a desktop notification when something goes out or fails (`POSTR_NOTIFY=off` to mute). Each morning it also runs a quick offline check and only notifies you if something needs a look.

## Logging in

Tokens live in the macOS Keychain. `~/.config/postr` only keeps the account list.

**YouTube.** Make a Google Cloud project, enable YouTube Data API v3, create a *Desktop app* OAuth client and save its JSON as `~/.config/postr/client_secret.json`. Add yourself as a test user, then `postr auth youtube --account podcast`.

**Instagram.** You need a public Creator or Business account and a Meta app (type Business) with the Instagram product. Newer apps only offer *API setup with Unified login*: the app has to sit in a business portfolio, you add your account as an Instagram Tester and accept the invite, and generate a token from a configuration with content publishing (pick "never" for expiry if offered, postr can't renew those). Older apps can use *Instagram login*, whose 60-day tokens postr renews itself. Either way, `postr auth instagram --account podcast` asks for the token without echoing it.

Instagram fetches media from a URL rather than taking an upload, so for anything Meta's direct upload can't take, postr serves the file through a short-lived [Cloudflare quick tunnel](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/do-more-with-tunnels/trycloudflare/). That needs `cloudflared`, no account.

**LinkedIn.** For your profile, create an app with *Share on LinkedIn* and *Sign In with OpenID Connect*, add `http://localhost:8723/callback` as a redirect URL, set `POSTR_LINKEDIN_CLIENT_ID` and `POSTR_LINKEDIN_CLIENT_SECRET`, and run `postr auth linkedin --account me`. A company page needs a second app with the Community Management API, which LinkedIn reviews first. Use the `POSTR_LINKEDIN_ORG_*` variables and `--org`. Logins last 60 days and postr warns you before they run out.

Tag people or pages in LinkedIn posts with `@[Exact Name](urn:li:organization:12345)`. A page's number is in its admin URL.

## The app

Run `postr` with no arguments. Six tabs: Home, YouTube, Instagram, LinkedIn, Queue and Accounts.

- **Home** shows the week ahead, then every account's posts in one list. `c` flips to a month calendar. Opening a day shows its posts as cards with their pictures. `e` opens the folder's `upload.md` in your editor.
- **The platform tabs** list each account's posts, with anything waiting in postr's queue on top. Instagram's own app won't show those as scheduled, because the API can't schedule.
- **Queue** holds every waiting, failed or sent post. You can change a post's time, retry it, cancel it, or post it again. Mark several with space (or `*` for all of one account's) and move or cancel them together. `P` pauses an account: its posts stay queued but nothing goes out until you resume it, with the option to push them all back by however long it was paused. ctrl+z undoes the last queue change, but never brings back a post that has gone out since.
- **Accounts** is where you add accounts, log in again, back up, and turn the scheduler on or off.

The keys for the current tab sit in a panel at the bottom (`?` hides it). `:` or ctrl+k searches across posts, accounts and actions, including "best times to post", which ranks the hours your posts did best at. `w` opens the selected post in your browser. `S` schedules the folder you started postr in.

The mouse works everywhere:
- click to select, click again to open
- right-click a post for its actions
- scroll with the wheel
- drag a queued post onto another day to move it (it keeps its time of day)

Nothing goes out without a review screen showing exactly what will be posted where. The review warns if the same clip or text is already queued or posted to that account. postr starts in **DRY RUN**, where enter only runs read-only checks (logins, files, limits). `D` switches to **LIVE**. Queued posts go out on time either way.

Thumbnails show next to the list. kitty and Ghostty get real images and other terminals get half blocks; `POSTR_IMAGES=kitty|blocks|off` overrides that. Queued videos get a frame grabbed with ffmpeg if you have it.

## Scheduling a folder

```sh
cd ep04
postr schedule --to yt,ig,li --dry-run
postr schedule --to yt,ig --start "tomorrow 18:00" --every 12h --yt podcast --ig podcast
```

postr picks up the videos in the folder (or its `reels/`, `shorts/` or `videos/`) and reads their text from an `upload.md` next to them, one section per file:

````md
### clip-1.mp4

**YouTube**

**Title:** Prompt engineering doesn't matter anymore #shorts

**Description:**
Two lines about the clip.

#AI #ClaudeCode

**Instagram**

```
Caption for Instagram.
```

**Collaborators:** guesthandle

**LinkedIn**

```
A longer post for LinkedIn.
```
````

The hashtags at the end of the description become YouTube tags. Add a `**First comment:** ...` line to have postr comment on the Instagram post right after it goes up (links, extra hashtags). A missing Instagram block falls back to the YouTube description, and LinkedIn falls back to Instagram. A `postr.json` with the same fields works too. With neither, titles come from file names. postr keeps track of what went where in `postr-*.json` files in the folder, so running it again only picks up what's left.

Times can be `now`, `18:00`, `tomorrow 9am` or `2026-12-20 18:00`. Gaps can be `90m`, `12h` or `2d`.

## Everything else

```sh
postr ig post clip.mp4 --caption-file caption.txt --collab guest --at "tomorrow 18:00"
postr li post demo.mp4 --text-file post.txt -a mycompany
postr yt upload clip.mp4 --title "..." --at "tomorrow 18:00"
postr yt list --scheduled
postr yt publish VIDEO --at "tomorrow 10:00"
postr backup export ~/postr.backup
postr queue move --account ig:podcast --after "dec 20" --by 1d
postr queue pause ig:podcast            # and: resume ig:podcast --shift
postr doctor                            # logins, scheduler, tools, limits, failures, duplicates
```

`postr help` lists the rest. Add `-a NAME` when you have more than one account on a platform.

`postr backup export` writes your logins, the YouTube client file, the queue and history into one file, encrypted with a passphrase (AES-256-GCM, PBKDF2 with 600k rounds). `postr backup import` sets them up on another machine. It leaves the queue out unless you pass `--with-queue`, because two machines running the scheduler would post everything twice. The file can post as you, so keep it somewhere safe.

## Limits

- YouTube: 10,000 quota units a day. An upload costs about 100. If you run out, run it again tomorrow and it carries on.
- Instagram: the daily post limit applies per account (`postr ig quota`). Reels can be up to 15 minutes.
- LinkedIn: MP4 videos up to 30 minutes.
- Custom YouTube thumbnails need a phone-verified channel.
