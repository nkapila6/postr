# /// script
# requires-python = ">=3.10"
# dependencies = ["pyte", "pillow"]
# ///
# Screenshot a TUI without opening a window: run it in a detached tmux
# session, send keys, capture the pane with its colours, draw that to a PNG.
#
#   uv run tuishot.py BIN COLS ROWS OUT.png [keys...]
#
# SHOT_BG / SHOT_FG  terminal colours; postr picks its light or dark palette from SHOT_BG
# SHOT_CWD           folder the app starts in (default: here)
# SHOT_WAIT          seconds to let it load before the first key (default 14)
# SHOT_FONT / SHOT_FONT_BOLD   a monospace .ttf drawn at 15px in 9x19 cells
# POSTR_THEME, POSTR_CHARTS and POSTR_HOME pass through to the app.
import os, subprocess, sys, time

import pyte
from PIL import Image, ImageDraw, ImageFont

binp, cols, rows, out = sys.argv[1], int(sys.argv[2]), int(sys.argv[3]), sys.argv[4]
keys = sys.argv[5:]
bg_hex, fg_hex = os.environ.get("SHOT_BG", "#161618"), os.environ.get("SHOT_FG", "#ebebec")

# its own server, so it never touches your tmux
tm = ["tmux", "-L", "postrshot", "-f", "/dev/null"]
subprocess.run(tm + ["kill-server"], capture_output=True)
envs = ["-e", "COLORTERM=truecolor"]
for k in ("POSTR_THEME", "POSTR_CHARTS", "POSTR_HOME"):
    if k in os.environ:
        envs += ["-e", k + "=" + os.environ[k]]
# the app asks the terminal whether it does RGB; say yes, or colours get rounded
# to 256. TMUX and TERM_PROGRAM are dropped so it doesn't ask your own tmux.
subprocess.run(tm + ["start-server", ";", "set", "-g", "default-terminal", "tmux-256color", ";",
                     "set", "-as", "terminal-features", ",*:RGB", ";",
                     "set", "-g", "window-style", f"bg={bg_hex},fg={fg_hex}", ";",
                     "new-session", "-d", "-c", os.environ.get("SHOT_CWD", os.getcwd()), "-x", str(cols), "-y", str(rows)] + envs +
               ["env", "-u", "TMUX", "-u", "TERM_PROGRAM", "TERM=xterm-256color", "COLORTERM=truecolor", binp], check=True)
time.sleep(float(os.environ.get("SHOT_WAIT", "14")))
for k in keys:
    subprocess.run(tm + ["send-keys", "-l", k])
    time.sleep(2.5)
cap = subprocess.run(tm + ["capture-pane", "-p", "-e", "-N"], capture_output=True).stdout
subprocess.run(tm + ["send-keys", "q"])
time.sleep(0.5)
subprocess.run(tm + ["kill-server"], capture_output=True)
open(out + ".ansi", "wb").write(cap)

screen = pyte.Screen(cols, rows)
# capture-pane ends lines with \n only, and a trailing one would scroll the top line away
pyte.ByteStream(screen).feed(cap.rstrip(b"\n").replace(b"\n", b"\r\n"))


def load_fonts():
    reg, bold = os.environ.get("SHOT_FONT"), os.environ.get("SHOT_FONT_BOLD")
    if reg:
        return ImageFont.truetype(reg, 15), ImageFont.truetype(bold or reg, 15)
    mine = os.path.expanduser("~/Library/Fonts/AnthropicMonoNerdFontMono-Regular.ttf")
    if os.path.exists(mine):
        return ImageFont.truetype(mine, 15), ImageFont.truetype(mine.replace("Regular", "Bold"), 15)
    return ImageFont.truetype("/System/Library/Fonts/Menlo.ttc", 15, index=0), ImageFont.truetype("/System/Library/Fonts/Menlo.ttc", 15, index=1)


font, bold = load_fonts()
cw, ch = 9, 19
hexrgb = lambda h: tuple(int(h.lstrip("#")[i:i + 2], 16) for i in (0, 2, 4))
BG, FG = hexrgb(bg_hex), hexrgb(fg_hex)


def col(c, default):
    if c == "default":
        return default
    if isinstance(c, str) and len(c) == 6:
        try:
            return tuple(int(c[i:i + 2], 16) for i in (0, 2, 4))
        except ValueError:
            pass
    named = {"black": (0, 0, 0), "red": (205, 49, 49), "green": (13, 188, 121), "brown": (229, 229, 16),
             "blue": (36, 114, 200), "magenta": (188, 63, 188), "cyan": (17, 168, 205), "white": (229, 229, 229)}
    return named.get(c, default)


img = Image.new("RGB", (cols * cw, rows * ch), BG)
d = ImageDraw.Draw(img)
for y in range(rows):
    line = screen.buffer[y]
    for x in range(cols):
        c = line[x]
        fg, bg = col(c.fg, FG), col(c.bg, BG)
        if c.reverse:
            fg, bg = bg, fg
        x0, y0 = x * cw, y * ch
        if bg != BG:
            d.rectangle([x0, y0, x0 + cw - 1, y0 + ch - 1], fill=bg)
        t = c.data
        if not t or t == " ":
            continue
        o = ord(t[0])
        # braille and eighth blocks are drawn by hand: fonts size them unevenly
        if 0x2800 <= o <= 0x28FF:
            bits = o - 0x2800
            pos = [(0, 0), (0, 1), (0, 2), (1, 0), (1, 1), (1, 2), (0, 3), (1, 3)]
            for i, (bx, by) in enumerate(pos):
                if bits & (1 << i):
                    cx, cy = x0 + 2 + bx * 4, y0 + 2 + by * 4
                    d.rectangle([cx, cy, cx + 2, cy + 2], fill=fg)
            continue
        if 0x2581 <= o <= 0x2588:
            n = o - 0x2580
            d.rectangle([x0, y0 + ch - ch * n // 8, x0 + cw - 1, y0 + ch - 1], fill=fg)
            continue
        d.text((x0, y0 + 1), t, font=bold if c.bold else font, fill=fg)
img.save(out)
with open(out + ".txt", "w") as f:
    f.write("\n".join(screen.display))
print("saved", out)
