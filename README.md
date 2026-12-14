<p align="center"><img src="assets/icon.svg" width="96" alt="postr"></p>

# postr

Schedule posts to YouTube, Instagram and LinkedIn from the terminal. Point it at a folder of clips, pick a cadence, and it posts each one at its slot with the right title, caption and tags for each platform.

One Go binary. The API clients are standard library; the interactive app uses Charm's Bubble Tea, Lip Gloss and Huh. Several accounts per platform, so your personal channel, a podcast and a company page can all live side by side.

![Home: the week strip and every account's posts in one timeline](assets/home.png)

## Install

```sh
go install github.com/nkapila6/postr/cmd/postr@latest
```

## How scheduling works

- **YouTube** schedules natively. postr uploads straight away as private with a publish time, and YouTube flips it public on time. Your laptop can be off.
- **Instagram and LinkedIn** have no scheduling in their APIs, so postr keeps those posts in a local queue and a small background service publishes them on time. Turn it on once with `postr daemon install`; it starts at login. Posts missed while the Mac was asleep go out when it wakes.

## Setup

Logins are stored in the macOS Keychain. `~/.config/postr` only holds the account list (names and expiry dates), never a token.

### YouTube

1. In Google Cloud Console, create a project and enable **YouTube Data API v3**.
2. Create an OAuth client of type **Desktop app**, download the JSON and save it as `~/.config/postr/client_secret.json`.
3. On the consent screen, add your Google account as a test user.

```sh
postr auth youtube --account personal
postr auth youtube --account podcast
```

Brand Account channels all hang off one Google login; Google asks which channel you mean each time.

### Instagram

Needs a Creator or Business account (free to switch to in the Instagram app) that's set to public.

1. At developers.facebook.com, create an app (use case **Other**, type **Business**) and add the **Instagram** product.
2. Generate a token for each account. New apps only offer **API setup with Unified login**; older ones may have *API setup with Instagram login*. postr takes a token from either.
   - Unified login needs the app to belong to a business portfolio. Create a configuration with content publishing, and pick "never" for token expiry if you can. Enter any https redirect URL you own (postr doesn't use it), add your account as an Instagram Tester, accept the invite on instagram.com (Settings > Website permissions > Apps and websites > Tester invites), then **Generate token**. It's shown once.
   - Instagram login: add the account and click **Generate token**.
3. Give the token to postr. It asks for it without echoing, so it stays out of your shell history, works out which kind it is, and asks which account if the token covers several:

```sh
postr auth instagram --account podcast
```

Instagram-login tokens last 60 days and postr renews them while the background service runs. Unified tokens last as long as the configuration says; postr can't renew those, so "never" saves you logging in again.

Instagram pulls media from a URL instead of taking an upload. postr first tries Meta's direct upload for Reels; when that isn't available it serves the file through a temporary [Cloudflare quick tunnel](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/do-more-with-tunnels/trycloudflare/) for the minute Instagram needs to fetch it, then shuts it down. That needs `cloudflared` (`brew install cloudflared`), no account.

### LinkedIn

Your own profile: at developer.linkedin.com, create an app and add **Share on LinkedIn** and **Sign In with LinkedIn using OpenID Connect** (both instant). In the Auth tab add `http://localhost:8723/callback` as a redirect URL.

```sh
export POSTR_LINKEDIN_CLIENT_ID=... POSTR_LINKEDIN_CLIENT_SECRET=...
postr auth linkedin --account me
```

A company page needs a separate app with only the **Community Management API**. LinkedIn grants it to registered companies (business email, legal details, and a page super admin verifies the app). LinkedIn doesn't publish a timeline; others report a few days.

```sh
export POSTR_LINKEDIN_ORG_CLIENT_ID=... POSTR_LINKEDIN_ORG_CLIENT_SECRET=...
postr auth linkedin --org --account mycompany
```

The page login asks for `w_organization_social`, `r_organization_social` (so the app can list the page's posts), `rw_organization_admin` and `w_member_social`. If LinkedIn refuses one, set your own list with `POSTR_LINKEDIN_ORG_SCOPES="w_organization_social rw_organization_admin"`.

To tag a company or person, write `@[Luxtron Systems](urn:li:organization:12345)` or `@[Jane Doe](urn:li:person:ID)` in the text. The name has to match their LinkedIn name exactly or it shows as plain text. A company's number is in its page admin URL (`linkedin.com/company/<number>/admin`); a person's ID isn't something LinkedIn shows you, so person tags are only practical for IDs you already have. Anything else with `@` is posted as plain text.

LinkedIn logins last 60 days with no automatic renewal; postr warns you a few days before.

`postr accounts` shows everything you're logged in to.

## Moving to another machine

```sh
postr backup export ~/postr.backup         # asks for a passphrase twice
postr backup import ~/postr.backup         # on the new machine
```

The file holds your logins (pulled out of the Keychain), the YouTube `client_secret.json`, the queue and the post history, encrypted with AES-256-GCM under a key from your passphrase (PBKDF2-SHA256, 600k rounds). It can post to every account in it, so treat it like a password. `--no-tokens` leaves the logins out and keeps only the account names; you log in again on the new machine.

Import puts the logins into the new machine's Keychain and skips anything already set up there (`--force` replaces it). It leaves the queue out unless you pass `--with-queue`, since two machines running the scheduler would post everything twice. `--dry-run` shows what it would do. In the app it's `b` and `B` on Accounts.

## The app

Run `postr` with no arguments. Tabs along the top, switch with `1`-`6`, `tab`, or a click:

- **Home**: the next 7 days as a strip (`<` `>` for other weeks), then every account in one timeline, coming up first (scheduled videos, queued posts), then what went out, plus failures. `c` swaps the list for a month calendar: arrows pick a day, `<` `>` change month, enter lists that day's posts. `s` schedules the folder you're in, `n` starts a post anywhere.
- **YouTube / Instagram / LinkedIn**: your accounts for that platform sit in a row under the tabs (`[` `]` or click to switch), with that account's posts below. Enter opens one.
  - YouTube: filter with `/`, `v` flips between all, scheduled and shorts. A video can be edited, published, rescheduled, captioned, thumbnailed, added to a playlist, deleted, and its comments read and replied to. `u` uploads, `s` stats, `p` playlists.
  - Instagram: what's queued in postr for that account on top (Instagram's API has no scheduled posts, so the app's own Scheduled list won't show them), then recent posts with likes and comments, and how much of the daily limit is used.
  - LinkedIn: queued posts on top too. LinkedIn won't let apps read your own profile's posts, so this lists what postr posted (kept in `history.jsonl`). Company pages also show the page's posts. `d` deletes, `o` lists the pages you admin.
- **Queue**: waiting, failed and sent Instagram/LinkedIn posts. Change a post's time, retry, cancel, or post it again (a copy at a new time, through the review). Also post what's due now, or a spec file.
- **Accounts**: add accounts (`a`) or log in again (enter). `b` backs everything up to a file, `B` restores one. Logging in hands the terminal to `postr auth` and comes back when it's done. The scheduler can be turned on and off here, and its log read.

Nothing is sent without a review. Posting, uploading, scheduling, editing or deleting a video, replying, playlists and posting due jobs all stop on a screen showing exactly what goes where, with the text as it will be posted (LinkedIn tags highlighted). `d` there is a dry run: read-only checks of the login, files, Instagram's daily limit, the LinkedIn text and whether the scheduler is on. `e` goes back to edit.

postr starts in **DRY RUN** mode (yellow badge in the header): enter on a review only runs the checks. `D` switches to **LIVE** (red badge) and back. The background scheduler isn't affected; anything already queued still goes out on time.

A panel at the bottom lists every key for the tab you're on. `?` hides it when you know them. `S` schedules the folder you're in from any tab; run postr from the episode folder or its `reels/` folder, it finds the `upload.md` either way.

![Home with the month calendar](assets/calendar.png)

The mouse works too: the wheel scrolls lists and menus, a click selects a row and a second click opens it, and tabs, accounts, week and calendar days, actions in a detail view and keys in the bottom panel are all clickable. Right-click a post for a menu of what you can do with it. `w` opens the selected post in your browser, from any tab or a post's detail view (with `POSTR_NO_BROWSER` set it just shows the link). Hold shift (option in some terminals) to select text the usual way.

YouTube and Instagram show the selected post's thumbnail beside the list and in its detail view. kitty and Ghostty get the real image; other terminals get a blockier version drawn with coloured half blocks. `POSTR_IMAGES=kitty|blocks|off` overrides the guess (tmux defaults to blocks). Pictures are cached in your user cache folder and cleared after two weeks.

## Scheduling a folder

```sh
cd ep04
postr schedule --to yt,ig,li --dry-run
postr schedule --to yt,ig --start "tomorrow 18:00" --every 12h --yt podcast --ig podcast
```

postr finds the videos in the folder (or in `reels/`, `shorts/` or `videos/` under it) and reads the text from `upload.md`, one section per file:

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

#AI #ClaudeCode
```

**Collaborators:** guesthandle

**LinkedIn**

```
A longer post for LinkedIn.
```
````

- The hashtags on the description's last line become YouTube tags, or add a `**Tags:** a, b` line.
- No Instagram block? The YouTube description is used. No LinkedIn block? The Instagram caption, then the YouTube description.
- Code fences around a caption keep it exactly as written.

Or use a `postr.json` instead:

```json
[
  {"file": "clip-1.mp4", "title": "...", "description": "...", "tags": ["ai"],
   "instagram": "caption", "linkedin": "post text", "collaborators": ["guesthandle"],
   "thumbnail": "clip-1.jpg", "captions": "clip-1.srt"}
]
```

With neither, titles come from the file names.

What went where is written to `postr-<account>.json`, `postr-ig-<account>.json` and `postr-li-<account>.json` in the folder, so running it again only picks up what's left, and the same folder can go to another account later.

Times accept `now`, `18:00`, `tomorrow 9am` or `2026-12-20 18:00`. Gaps accept `90m`, `12h` or `2d`.

## One-off posts

```sh
postr ig post clip.mp4 --caption-file caption.txt --collab guest --at "tomorrow 18:00"
postr ig post a.jpg b.jpg c.mp4 --caption "a carousel"
postr li post demo.mp4 --text-file post.txt -a mycompany
postr yt upload clip.mp4 --title "..." --tags a,b --at "tomorrow 18:00"
```

## YouTube management

```sh
postr yt list --scheduled              # or --shorts, --privacy unlisted
postr yt show VIDEO                    # an id or any youtube link
postr yt edit VIDEO --title "..." --tags a,b
postr yt publish VIDEO                 # public now; --at WHEN to reschedule
postr yt delete VIDEO                  # makes you type the title
postr yt stats [VIDEO]
postr yt captions VIDEO subs.srt
postr yt thumbnail VIDEO thumb.jpg
postr yt comments VIDEO
postr yt reply COMMENT_ID "thanks!"
postr yt playlists | playlist-create TITLE | playlist-add PLAYLIST VIDEO
```

`postr help` has everything. Add `-a NAME` to any `yt`, `ig` or `li` command when you have more than one account; without it postr asks.

## Limits worth knowing

- YouTube: 10,000 quota units a day. An upload is about 100, captions 400, reads 1. If you hit it, rerun tomorrow and postr carries on.
- Instagram: 50 posts per account per 24 hours (`postr ig quota`). Reels up to 15 minutes; images JPEG (PNGs are converted for you).
- LinkedIn: videos up to 30 minutes as MP4.
- Custom YouTube thumbnails need a phone-verified channel.
