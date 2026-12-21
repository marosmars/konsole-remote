#!/bin/sh
# Build konsole-attach (static, stripped) and put it in ~/.local/bin.
set -e
cd "$(dirname "$(readlink -f "$0")")"
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o konsole-attach .
mkdir -p "$HOME/.local/bin"
install -m 755 konsole-attach "$HOME/.local/bin/konsole-attach"
echo "Installed: $HOME/.local/bin/konsole-attach ($(du -h konsole-attach | cut -f1))"
if ! grep -qs '^EnableSecuritySensitiveDBusAPI=true' "$HOME/.config/konsolerc"; then
  echo "Typing needs: [KonsoleWindow] EnableSecuritySensitiveDBusAPI=true in ~/.config/konsolerc (restart Konsole)."
fi
