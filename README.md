<p align="center"><img src="assets/icon.svg" width="96" alt="postr"></p>

# postr

![Home: account stats, charts, where views come from, and what goes out next](assets/home-v3.png)
![The month calendar](assets/calendar.png)

Docs: https://nkapila6.github.io/postr-docs/

I cut a podcast into a pile of short clips every week and got tired of uploading each one three times. postr takes a folder of clips and posts them to YouTube, Instagram and LinkedIn on a schedule, with the right text for each. Several accounts per platform are fine.

One Go binary for the CLI and the terminal app, plus an optional native window. API clients are plain standard library, the terminal app is Bubble Tea, Lip Gloss and Huh, the window is [MyGo](https://github.com/egoist/mygo).

```sh
brew install nkapila6/tap/postr
# or
curl -fsSL https://raw.githubusercontent.com/nkapila6/postr/main/install.sh | sh
# or
go install github.com/nkapila6/postr/cmd/postr@latest
go install github.com/nkapila6/postr/cmd/postr-gui@latest   # the window, with go install only
```

Then:

```sh
postr daemon install   # once, so queued posts go out on time (macOS and Linux)
postr                  # the app
postr update           # later: latest release, scheduler restarted on it if anything changed
```

Each of these gets you both pieces: `postr` (the CLI and terminal app) and `postr-gui` (the window, `postr gui`). The curl script grabs the right build for your Mac or Linux box from the latest release, checks its checksum and puts both in `~/.local/bin` (`POSTR_INSTALL_DIR` to change that, `POSTR_VERSION=v0.0.1` for a specific release).

## How posting works

| Platform | How it's scheduled | Needs your Mac on? |
|---|---|---|
| YouTube | uploaded right away as private, YouTube publishes it at the time | no |
| Instagram | waits in postr's queue, the scheduler sends it | yes |
| LinkedIn | waits in postr's queue, the scheduler sends it | yes |

The scheduler starts at login, catches up after sleep, and notifies you when it starts, when a post starts going out, and when it went out, failed or got held. It also:
- checks things over each morning and only pings you if something's off
- sends a short "your week" summary on Sunday evening

Right before anything goes out, the scheduler looks for the same media or caption already posted to that account, in postr's records and on the account itself (Instagram, last 25 posts). A match is held instead of posted. Retry it from the Queue tab, or `postr queue retry ID`, if you really want it twice.

Posting from the app goes through a review screen first. The app starts in preview (`app sends: preview` in the header, enter only runs checks); `D` switches to live, where enter posts. That only covers posting from the app: the scheduler posts queued items at their time either way, and the header shows what it's doing (`scheduler running`, what's posting now, what's next). The app picks up new posts, failures and queue changes on its own every couple of seconds.

How the pieces fit: every front end reads and writes the same state folder, and only the scheduler posts. So you can have the CLI, the app and the window open at once and they all show the same thing.

```mermaid
flowchart TB
  cli["postr (CLI)<br/>scripts, queue add"]
  tui["postr (app)<br/>same binary"]
  gui["postr-gui<br/>native window"]
  state[("~/.config/postr<br/>queue.json, history.jsonl,<br/>publishing.json, settings")]
  sched["scheduler<br/>launchd / systemd, the only thing that posts"]
  yt["YouTube, LinkedIn"]
  ig["Instagram"]
  tun["tunnel<br/>devtunnel, then cloudflared"]

  cli --> state
  tui --> state
  gui --> state
  state -- "queue" --> sched
  sched -- "status, history" --> state
  sched --> yt
  sched --> ig
  tun -- "media link" --> ig
```

## The app

Seven tabs: Home, YouTube, Instagram, LinkedIn, Queue, Accounts, Settings. The bottom line shows a few keys, `?` opens all of them.

**Home views**

| Key | View |
|---|---|
| | every stat on one page, scroll with j/k, the wheel or page keys |
| `v` | switch between the stats page and the full post list |
| `c` | month calendar, enter on a day shows its posts as picture cards |
| `L` | lanes: one row per account, one column per day |
| `H` | activity heatmap for the last 6 months |
| `B` | best times: weekday by hour, shaded by average views |
| `C` | comments from every account, enter to reply |

**The stats on Home**

Each account keeps one colour everywhere: its tile, the charts, the lanes, what's next.

- a line on top: what's posting right now, the next three posts, and anything failed or held
- a tile per account: subscribers or followers with the week's change (green up, red down), posts and likes in the last 30 days
- views over the last 30 days stacked by channel, posts by account (donut), your top YouTube posts
- where YouTube views come from (Shorts feed, search, other sites...) and a world map of views by country, with the top countries named
- the videos that brought in subscribers, all time (also shown as +N next to each video in the YouTube tab)
- posts per day for 26 weeks, what's going out next, and each account's best hour to post
- a posting pulse: posts sent per day above the line, the likes they got below
- a post's own page has a line chart of its views or likes over time, from the daily snapshots
- a video's page has its audience retention curve: how many viewers are still watching at each point, and when half of them are gone

Watch time, traffic sources, countries, subscribers per video and retention come from the YouTube Analytics API (see Logging in). YouTube's numbers run about 2 days behind, so brand new videos show "no data yet".

API answers are cached in `~/.config/postr/cache` so reopening postr doesn't refetch everything: post lists for 15 minutes, account stats for 6 hours, retention for a day. `r` refetches.

Charts are drawn with [tuios plot](https://tuios.dev/docs/libraries/plot) in your theme's colours.

**Handy keys**

| Key | Does |
|---|---|
| `:` or ctrl+k | search posts, accounts and actions |
| `w` | open the post in your browser |
| `S` | schedule the folder you're in |
| `F` | fill empty days with clips not posted yet |
| `e` | edit `upload.md` in your editor |
| ctrl+z | undo the last queue change |

**Queue**
- shows everything coming up, including YouTube's scheduled videos (read-only, enter opens them to reschedule), then drafts, then what's done
- `a` filters by account, `s` by state (waiting, drafts, needs you, posted)
- `c` change time, `t` retry, `p` post again, `x` cancel, `e` moves a post to drafts or back on the schedule, ctrl+z undoes (YouTube included)
- enter opens a post: change its time, edit its text, move it to drafts, duplicate it as a draft
- space marks posts, `*` marks all of one account's, `m` moves them by `1d`, `-12h`...
- `A` lines posts up with the same clip on another platform
- `P` pauses an account, nothing of it goes out until you resume

**Mouse:** click to select, click again to open, right-click for actions, drag a queued post to another day.

## The window

![The window: account numbers, charts, and what goes out next](assets/gui-home-dark.png)

`postr gui` opens a native window (no browser, no web page) drawn with MyGo. It's a separate binary, `postr-gui`, so the CLI stays small; `postr gui` finds it next to `postr` or on your PATH.

The first `postr gui` also makes it a normal app: `~/Applications/postr.app` on macOS (Launchpad, Spotlight, keep it in the Dock), a launcher entry with the icon on Linux. `postr update` keeps it in step. postr builds the app on your machine, so macOS opens it without the unverified-developer warning. `postr gui --install` makes or refreshes it without opening the window.

It shows the same things as the terminal app, from the same files and logins, so there's nothing to log in to again:

- **Home**: queue, logins, posts this week, every account's numbers with a sparkline, YouTube views by day, posts by account, up next, top posts, posting days
- **Queue**: what's waiting by day, drafts, what failed or got held (Retry, Post anyway). Filter by state, account or platform, or search. Click a post to change its time, text or account, move it to drafts, duplicate or remove it. Tick a few to move them all by `1d`, send them to drafts or remove them
- **Calendar**: a month or a week of posted and queued posts. Drag a post onto another day to move it (it keeps its time of day; in the week view, drop it on an hour to change that too), or drag a draft from the tray to schedule it. Click a day for its full list, a post to open it
- **New drafts**: the New draft button, Cmd+N, or drop a video or picture anywhere on the window. Pick the accounts, write the text, and it's saved as a draft through `postr post --draft`, with the same checks as any post
- **Accounts**: login state, queued count, last post, pause and resume an account
- **Settings**: the same settings as `postr config`, written through it

![Queue](assets/gui-queue.png)
![A post open for editing](assets/gui-post.png)
![Calendar, with a day open](assets/gui-calendar.png)
![The week view](assets/gui-week.png)

Every change in the window can be taken back: Undo shows next to the message, or press Cmd+Z. A post that went out in the meantime stays sent, and anything YouTube already holds gets its old time back too. A post that's going out right now can't be changed until the scheduler is done with it.

| Key | Does |
|---|---|
| Cmd+1 to Cmd+5 | Home, Queue, Calendar, Accounts, Settings |
| Cmd+N | new draft |
| Cmd+F | search the queue |
| Cmd+Z | undo the last change |
| Cmd+R | refresh the numbers |
| Delete | remove the ticked posts (asks first) |
| Escape | untick, leave layout editing, close the day panel |

On Linux, Ctrl instead of Cmd. If the `postr` the window finds is older than the window, it says so at the top instead of failing when you move a post.

The charts answer back: hover a day, a slice or a point for its numbers, click a name in the views legend to hide that account, click a posting day to open that month, click a top post to open it.

![Hovering a day in the views chart](assets/gui-hover.png)

Home is yours to arrange: **Edit layout** lets you drag blocks around by their handle, make one small, large or full width, or hide it. That's kept in `~/.config/postr/gui.json`. The arrow at a chart's corner opens it big, with a range (7, 14 or 28 days of views, up to 90 days of posts, a year of posting days).

![Editing Home's layout](assets/gui-home-edit.png)
![The views chart enlarged](assets/gui-zoom.png)

### Layouts

Pick the window's frame in Settings (window or TUI), or with `postr config set layout top` (`sidebar`, `top`, `rail` or `side`; `POSTR_LAYOUT` works too). An open window switches as soon as it changes. `postr gui -layout rail` tries one for a single run without saving it.

**top**: tabs and the scheduler's status in a bar across the top, the dashboard full width.

![Top bar layout](assets/gui-layout-top.png)

**rail**: a slim strip of icons, accounts at the bottom.

![Icon rail layout](assets/gui-layout-rail.png)

**side**: a soft sidebar with the page on a raised sheet, shown in light mode.

![Soft sidebar layout](assets/gui-layout-side.png)

The window never posts. The scheduler does, as always; the window reads the state files every couple of seconds, so a post going out, failing or finishing shows up on its own. Its edits go through the same locked queue file as the CLI, and anything that changes a post's time runs `postr queue schedule` or `postr queue draft`, so YouTube hears about it the same way. Numbers from the platforms load in the background, are cached like the terminal app's, and refresh every 15 minutes or when you hit Refresh.

It comes with the Homebrew formula and the curl script, and `postr update` keeps it in step with `postr`. With `go install`, add `go install github.com/nkapila6/postr/cmd/postr-gui@latest` too. `postr-gui -shot DIR` draws every page to PNGs without opening a window, which is how the screenshots here are made.

## What the review checks

| Check | Example |
|---|---|
| logins and limits | Instagram has 86 of 100 posts left today |
| files | video found, 6.0 MB |
| duplicates | same clip already posted to this account, checked against what's actually live |
| captions | YouTube title over 70 characters, more than 5 Instagram hashtags, leftover `{{` or `TODO` |
| spacing | same clip on YouTube 6 days away from Instagram |
| paused accounts | this one waits until you resume |

It also shows a phone-style preview, cut where each app cuts it.

`postr doctor` runs the same kind of checks over everything at once.

## Scheduling a folder

```sh
cd ep04
postr schedule --to yt,ig --start "tomorrow 18:00" --every 24h --yt podcast --ig podcast --dry-run
```

postr finds the videos (in the folder or its `reels/`, `shorts/`, `videos/`) and reads their text from `upload.md`:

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
**First comment:** link in bio

**LinkedIn**

```
A longer post for LinkedIn.
```
````

- hashtags at the end of the description become YouTube tags
- missing Instagram text falls back to the YouTube description, LinkedIn falls back to Instagram
- what went where is logged in `postr-*.json` next to the clips, so a rerun only picks up what's left
- times: `now`, `18:00`, `tomorrow 9am`, `2026-12-20 18:00`. Gaps: `90m`, `12h`, `2d`
- `--start best` keeps the gap's days but posts at the hours the account's past posts did best (the `B` view in the app), from tomorrow. Twice a day takes the top two hours. With several accounts it follows YouTube's history first, and with too few posts to tell it uses 18:00. The schedule form takes `best` too

## Logging in

Tokens go in the macOS Keychain.

| Platform | What you need | Command |
|---|---|---|
| YouTube | Google Cloud project with YouTube Data API v3 (and YouTube Analytics API for watch time), a *Desktop app* OAuth client saved as `~/.config/postr/client_secret.json`, yourself as test user | `postr auth youtube --account podcast` |
| Instagram | Creator or Business account, a Meta Business app with the Instagram product, a token with content publishing | `postr auth instagram --account podcast` |
| LinkedIn profile | app with *Share on LinkedIn* and *Sign In with OpenID Connect*, redirect `http://localhost:8723/callback`, `POSTR_LINKEDIN_CLIENT_ID` / `_SECRET` | `postr auth linkedin --account me` |
| LinkedIn page | a second app with the Community Management API (LinkedIn reviews it), `POSTR_LINKEDIN_ORG_*` | `postr auth linkedin --org` |

- Instagram pulls media from a URL. When direct upload can't take a file, postr serves it through a short-lived tunnel, see [Tunnels](#tunnels).
- LinkedIn logins last 60 days, postr warns before they run out.
- YouTube logins from before watch time was added don't have the analytics permission. Log in again (Accounts, then the account, then re-login) to get it.
- Instagram views, reach and saves need `instagram_business_manage_insights` on the token. Without it postr shows likes and comments only.
- Tag on LinkedIn with `@[Exact Name](urn:li:organization:12345)`.

## Command line

```sh
postr ig post clip.mp4 --caption-file caption.txt --at "tomorrow 18:00"
postr li post demo.mp4 --text-file post.txt -a mycompany
postr yt upload clip.mp4 --title "..." --at "tomorrow 18:00"
postr queue move --account ig:podcast --after "dec 20" --by 1d
postr queue align ig:podcast --to yt:podcast
postr queue pause ig:podcast            # resume ig:podcast --shift
postr post spec.json --draft            # saved, never posted until you schedule it
postr queue draft ID                    # take a post off the schedule
postr queue schedule ID "fri 18:00"     # a draft (or any post) back on, at that time
postr doctor
postr summary
postr backup export ~/postr.backup
postr update                            # --force for a release rebuilt under the same version
```

`postr update` updates the way you installed: through Homebrew, or for the curl script by downloading the release and checking its checksum. Then it runs `postr daemon install` with the new build. Already on the latest, it says so and restarts nothing. A broken Homebrew tap elsewhere doesn't stop it, it warns and upgrades with what brew already has. A reinstall holds new posts, waits for one that's going out to finish, refuses to swap in an older build (`--force` to do it anyway), and checks the new scheduler came up. Its restart doesn't count toward the crash guard, which pauses accounts when the scheduler restarts 3 times in 5 minutes.

**The scheduler** is a launchd agent on macOS and a systemd user service on Linux (`~/.config/systemd/user/postr.service`). Both restart it if it dies and start it at login. Logs go to `~/Library/Logs/postr.log` or `~/.local/state/postr/postr.log`. On Linux a user service stops when you log out, unless you run `loginctl enable-linger $USER` once; on a server that's what you want.

**Drafts** sit in the queue with the status `draft`. The scheduler skips them, older builds included, since it only looks at waiting posts. When a post already uploaded to YouTube (postr uploads early and lets YouTube release it) moves or becomes a draft, postr changes its release time on YouTube too, or takes the release away so it stays private. One that's already public stays public.

`postr help` has the rest. Add `-a NAME` when a platform has more than one account.

**Backups** hold your logins, the queue and history, encrypted with a passphrase (AES-256-GCM). `import` leaves the queue out unless you pass `--with-queue`, since two machines running the scheduler would post everything twice.

## Settings

The Settings tab (7) changes them in place: enter for the next choice, `r` for the default. From a shell it's `postr config`:

```sh
postr config                    # every setting, and where its value comes from
postr config set theme nkapila
postr config reset theme
```

They're saved in `~/.config/postr/settings.json`. Where a setting has an environment variable, the variable wins over the file. The TUI, the window and `postr config` group them the same way:

| Section | Setting | Variable | Does |
|---|---|---|---|
| Window | `layout` | `POSTR_LAYOUT` | the window's frame: `sidebar`, `top`, `rail` or `side` (see Layouts) |
| Terminal app | `theme` | `POSTR_THEME` | `default`, `catppuccin`, `gruvbox`, `nord`, `mono`, `nkapila` (the docs site's colours) |
| | `charts` | `POSTR_CHARTS` | `braille` (default), `blocks` or `ascii`, for fonts that draw braille badly |
| | `images` | `POSTR_IMAGES` | `auto`, `kitty`, `blocks` or `off` (auto gives kitty and Ghostty real images) |
| | `keys` | | `shown` opens postr with the keys panel up; `?` toggles it either way |
| | `start` | | `live` opens the app with sending live instead of preview; `D` switches either way |
| Scheduler | `every` | | how often the scheduler checks the queue: `15s` up to `1h`, `30s` by default. A post can go out up to this late. In the app the scheduler restarts once, when you leave Settings |
| | `notify` | `POSTR_NOTIFY` | `off` mutes desktop notifications |
| | `webhook` | `POSTR_WEBHOOK` | a URL that also gets the scheduler's notices: posted, failed, held, logins that need you |
| Posting | `tunnels` | `POSTR_TUNNELS` | which tunnels Instagram media goes through, tried left to right until one works: `devtunnel,cloudflared` (default), `cloudflared,devtunnel`, `devtunnel` or `cloudflared` |

**Webhook.** Set it and you hear about a failed or held post away from your desk. Setting it sends a test message.

```sh
postr config set webhook https://ntfy.sh/some-long-random-topic   # then subscribe in the ntfy app
postr config set webhook off
```

An ntfy URL gets plain text with a title, which reads well as a phone notification. Anything else gets JSON: `title`, `message`, `host`, `time`, plus the whole text under `text` and `content`, which is what Slack and Discord webhooks read, so those work as they are. Your own endpoint can use whichever fields it likes. "Posting" and "scheduler started" aren't sent; they'd fire on every post and restart. A webhook URL is effectively a password (anyone with it can post to your channel or topic), so `postr config` shows it masked; `POSTR_WEBHOOK` keeps it out of the file.

`POSTR_HOME` moves postr's files, default `~/.config/postr`.

### Tunnels

Instagram won't take a file, only a public URL it downloads from. Reels try a direct upload first; photos, carousels and any reel that upload refuses get served from your Mac through a tunnel that lives only until Instagram has the file. Each file sits behind a random path.

| Tunnel | Install | Login | Notes |
|---|---|---|---|
| `devtunnel` (Microsoft Dev Tunnels, what VS Code's port forwarding uses) | `brew install --cask devtunnel` | yes, once: a GitHub or Microsoft account | Fast (a 50 MB file in about 5 seconds when tested) and reachable straight away. 5 GB a month on the free tier. Temporary tunnels are deleted when postr closes them |
| `cloudflared` (Cloudflare quick tunnel) | `brew install cloudflared` | no, no account needed | Since December 2026 a new tunnel's address can take a few minutes to appear, so postr waits up to 10 minutes for it |

Setting up Dev Tunnels:

```sh
brew install --cask devtunnel
devtunnel user login -g      # GitHub; plain `devtunnel user login` for a Microsoft account
devtunnel user show          # should say "Logged in as ..."
```

The login is stored by devtunnel, not postr, and the scheduler uses it from then on. If it ever lapses, `postr doctor` and the morning check say so, and postr falls back to the next tunnel in the list. Cloudflare needs nothing beyond the install.

postr tries them in the order of the `tunnels` setting and moves on when one doesn't come up.

```sh
postr config set tunnels cloudflared,devtunnel   # Cloudflare first
postr config set tunnels devtunnel               # only Dev Tunnels
```

## Limits

| Platform | Limit |
|---|---|
| YouTube | 10,000 quota units a day, an upload is about 100. Custom thumbnails need a verified channel |
| Instagram | 100 posts a day per account, Reels up to 15 minutes, 5 hashtags |
| LinkedIn | MP4 up to 30 minutes |
