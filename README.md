# konsole-remote

Use your open Konsole tabs from your phone. Every tab is in a strip at the
top; the shown tab fills the screen, updates live, and gets everything you
type. The tabs stay where they are on the desktop.

```
phone (Termux) ──ssh──► konsole-attach ──D-Bus──► Konsole tabs
```

Made with Claude Code sessions in mind: Claude Code's output (your messages,
tool calls, results, diffs, menus) is coloured so it reads well on a small
screen.

<table>
<tr>
<td><img src="docs/claude.png" width="200" alt="A Claude Code tab: tool calls, a failing test in red, a diff, the input box"></td>
<td><img src="docs/permission.png" width="200" alt="A permission prompt, the selected option highlighted"></td>
<td><img src="docs/menu.png" width="200" alt="The menu over a tab"></td>
<td><img src="docs/keyboard.png" width="200" alt="Typing: the key bar above Termux's key row and the phone keyboard"></td>
</tr>
<tr>
<td>A Claude Code tab</td>
<td>Permission prompt</td>
<td>Menu (≡)</td>
<td>With the keyboard up</td>
</tr>
</table>

Top: every tab, tap one to show it (● live, or how long it has been idle).
Bottom: the status line, with a `wrap` / `pan` switch on the right, and the
key bar; with the keyboard up, Termux's own key row sits under it.

## Desktop

### Install

```sh
./install.sh            # builds a static binary into ~/.local/bin/konsole-attach
```

One Go binary (3.5 MB, about 9 MB RAM while running). Building needs Go 1.26
or newer.

Typing into tabs needs one Konsole setting. Add it to `~/.config/konsolerc`
and restart Konsole:

```ini
[KonsoleWindow]
EnableSecuritySensitiveDBusAPI=true
```

With this setting on, any program running as you can type into your Konsole
tabs over D-Bus. Without it, konsole-attach can only show them.

### SSH key for the phone

Give the phone its own key and let that key run nothing but konsole-attach:

```sh
ssh-keygen -t ecdsa -b 256 -f ~/.ssh/phone-konsole -C phone-konsole
echo "restrict,pty,command=\"$HOME/.local/bin/konsole-attach\" $(cat ~/.ssh/phone-konsole.pub)" >> ~/.ssh/authorized_keys
```

`restrict` turns off forwarding and the rest, `pty` gives the terminal back,
and `command=` runs konsole-attach whatever the client asks for. Copy the
private key `~/.ssh/phone-konsole` to the phone (next section), then delete it
from the desktop.

**The key is still as good as a shell:** konsole-attach types into your tabs,
and a shell tab runs what it is given. Keep the phone locked, or give the key
a passphrase.

## Phone: Termux

[Termux](https://termux.dev) is the recommended client. It sends taps (tap a
tab to switch, tap the keys), its key row has a keyboard toggle, and its SSH
is OpenSSH. Both the Google Play and the F-Droid build work.

```sh
pkg install -y openssh
mkdir -p ~/.ssh && cp <where you put it>/phone-konsole ~/.ssh/konsole && chmod 600 ~/.ssh/konsole
cp <this repo>/phone/k $PREFIX/bin/k && chmod 755 $PREFIX/bin/k
k
```

`k` asks for your desktop user and address on its first run. All addresses
share one pinned host key (`HostKeyAlias`), so adding an address later doesn't
trust a new key.

### Connect when Termux opens

Add to `~/.bashrc`:

```sh
if ! pgrep -x ssh >/dev/null 2>&1; then
  k && exit
fi
```

Opening Termux then shows your tabs; ✕ quits and closes Termux. A second
Termux session (left drawer → +) gives a plain shell while one is connected.

### Connection settings

`k` keeps the user and the desktop's addresses in
`~/.config/konsole-remote.conf` and tries the addresses in order, so a laptop
with both Wi-Fi and a docked Ethernet address works either way. To see or
change them:

- ≡ menu: the title shows the address you're connected through; **c** opens
  the settings screen (add, delete, reorder addresses, change the user, test).
  Enter saves and reconnects.
- When no address answers, `k` offers retry, settings or a plain shell.

### Key row and font

One key row with a keyboard toggle, in `~/.termux/termux.properties`:

```
extra-keys = [['KEYBOARD','ESC','TAB','CTRL','ALT','UP','DOWN','LEFT','RIGHT']]
terminal-toolbar-height = 1.3
```

Use key names only: Termux reads this file as Latin-1, so symbols come out
garbled. Run `termux-reload-settings` after editing. A long-press on the
keyboard button in the left drawer turns the key row on or off; if it's gone,
that brings it back.

Termux shows its key row only while the phone keyboard is up. konsole-attach
notices (the screen grows when the keyboard hides) and switches its bar:

| Keyboard | konsole-attach's key bar |
|---|---|
| up | ≡ S-Tab ⏎ ^C ✕ (Termux's row adds ESC TAB CTRL ALT and arrows) |
| hidden | ⌨ ≡ Esc S-Tab ↑ ↓ ⏎ ^C ✕ |

⌨ stops konsole-attach from taking taps for a moment, so your next tap
reaches Termux and opens the keyboard.

**Voice input:** Termux's terminal tells the keyboard it is a password-type
field, so Gboard's microphone is off there. Swipe Termux's key row left: it
becomes a plain text field where dictation works, and Enter sends the text to
the shown tab. Swipe right for the keys again.

The default font is hard to read. Copy any monospace TTF to
`~/.termux/font.ttf` and run `termux-reload-settings` (for example Hack,
`/usr/share/fonts/truetype/hack/Hack-Regular.ttf` on Ubuntu). Pinch to zoom.

`k` passes `termux` to the desktop. With a forced command the client can't
pass arguments, but sshd hands them over as `SSH_ORIGINAL_COMMAND`;
konsole-attach then shows only the keys Termux's row lacks.

## Use

| Input | Action |
|---|---|
| tap a tab in the strip, or F1 | show that tab / the next tab |
| vertical swipe | scroll; the view pauses while you're scrolled up |
| tap `paused ↓N` in the status bar | back to the bottom |
| ≡, F2 or Ctrl-] | menu |
| `wrap` / `pan` on the right of the status line | switch between them |
| ✕, or ≡ → q | quit |
| anything else | typed into the shown tab, Ctrl-C included |

Menu: **c** connection settings, **n / p** next / previous tab, **r** reload
the tab list, **w** wrap / pan, **f** follow the bottom, **k** key bar on/off,
**t** send Tab, **]** send a literal Ctrl-], **q** quit. Rows can be tapped.

**Wrap** (the default when a tab is wider than the phone) folds long lines to
the phone's width, with a hanging indent. **Pan** keeps the exact layout and
shows a phone-wide slice; tap the left or right quarter of the screen to move
sideways (‹ › at the edges show there is more).

### Other clients

Any SSH client works with a keyboard: F1 next tab, F2 menu, `q` in the menu to
quit. Clients that send taps get the key bar after the first tap; for one
without mouse support, have it ask for `nokeys` (or run `konsole-attach
-keys=false`). Only one konsole-attach runs at a time: a new one ends the
previous one, so a phone app can't leave a stale session behind.

To see what a client sends, set `KONSOLE_REMOTE_LOG=<file>` (for example in
the key's `command=`) to log the raw input bytes.

## Limits

konsole-attach reads tabs over Konsole's D-Bus API:

- **Text only.** Colours are guessed from the text. Things shown only by
  colour, like Claude Code's grey suggested next message, can't be told apart
  from typed text.
- **No cursor position.**
- **Polling:** about 8×/s while the tab changes or you type, 2×/s when idle.
- **Visible screen only, no scrollback.** Konsole keeps the history, but D-Bus
  can't read it (`getAllDisplayedTextList` and `getDisplayedTextList` return
  visible lines only; checked on Konsole 25.12). Rebuilding it from polls would lose anything longer than a
  screen that appears between two polls. Scroll on the desktop for older
  output.

A Konsole plugin would lift these limits and the D-Bus setting.

## License

MIT
