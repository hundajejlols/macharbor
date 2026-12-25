# Headless Mac mini & start at login

MacHarbor is designed to run unattended on a headless Mac mini (no monitor,
keyboard, or mouse) and also works on any other Apple Silicon or Intel Mac.

## Start at login (`launchd`)

The browser setup installs a `launchd` user agent automatically if you leave
**Start MacHarbor when I log in to this Mac** enabled. It runs `macharbor serve`
on login and restarts it within 10 seconds if it exits with an error (such as a
crash or a busy port).

To install the agent later, or to change its `serve` flags, use the scripts
included with every release:

```sh
cd ~/macharbor
base=https://github.com/hundajejlols/macharbor/releases/latest/download
curl -fsSLO "$base/macharbor-launchd-install.sh"
curl -fsSLO "$base/macharbor-launchd-uninstall.sh"
shasum -a 256 -c SHA256SUMS --ignore-missing   # must print "OK" for each file
sh macharbor-launchd-install.sh "$HOME/macharbor/macharbor" --allow-tailscale
```

Pass any `serve` flags after the binary path, using absolute paths. Running the
script again replaces the installed agent. In a clone of the repository, the
scripts live at `deploy/launchd/install.sh` and `deploy/launchd/uninstall.sh`.

| Task | Command |
| --- | --- |
| Status | `launchctl print gui/$(id -u)/com.macharbor.serve` |
| Restart (new password or binary) | `launchctl kickstart -k gui/$(id -u)/com.macharbor.serve` |
| Remove | `sh ~/macharbor/macharbor-launchd-uninstall.sh` |
| Log | `~/macharbor/macharbor.log` (not rotated) |

A clean stop (`kill <pid>`) is not restarted automatically: MacHarbor stays down
until the next login or a `kickstart`. macOS lists the agent under **System
Settings → General → Login Items & Extensions**; turning it off there disables
it.

## Running unattended (headless Mac mini)

To bring a headless Mac mini back online by itself after a reboot or a power
loss:

1. **Automatic login:** System Settings → Users & Groups → **Automatically log
   in as** (FileVault must be off).
2. **Power recovery:** System Settings → Energy → **Start up automatically
   after a power failure**.
3. **Prevent sleep:** System Settings → Energy → **Prevent automatic sleeping
   when the display is off**.
4. **OrbStack at login:** OrbStack → Settings → General → start at login.

> [!NOTE]
> Automatic login leaves the Mac's local session unlocked for anyone with
> physical access to the machine; that is the standard trade-off of an
> unattended home server. MacHarbor runs as a user agent rather than a system
> daemon because OrbStack runs inside a logged-in user session.

## Command-line options

| `serve` flag | Default | Meaning |
| --- | --- | --- |
| `--listen` | `:8443` | Address and port to listen on. |
| `--data-dir` | `~/Library/Application Support/MacHarbor` | Password hash, TLS certificate, metric history, console logins, and settings. |
| `--allow-tailscale` | Setup choice (else off) | Also accept connections from your Tailscale network. `--allow-tailscale=false` forces it off. |
| `--console-idle` | `15m` | Close a console after this long without input or output (minimum `30s`). |
| `--no-update-check` | off | Do not check GitHub once a day for newer releases. |

Other commands:

- `macharbor version` — print the installed version.
- `macharbor update` — check, install, or roll back releases (see
  [Updating](updating.md)).
- `macharbor admin set-password --user <name>` — set or change the panel
  password from the terminal (restart MacHarbor afterwards).
- `macharbor ls` and `macharbor enter <id|name>` — list workloads and open a
  shell from the terminal (see [Console & `mhb`](console.md)).

## Browser downloads (macOS quarantine)

If you downloaded the binary with a web browser instead of `curl`, macOS marks
it with a quarantine attribute and blocks execution because the binary is not
notarized yet. Clear the flag once:

```sh
xattr -d com.apple.quarantine ~/macharbor/macharbor
```

## Building from source

Requires Go 1.27 or later and Node.js 22.12 or later.

```sh
git clone https://github.com/hundajejlols/macharbor.git
cd macharbor
make build        # builds the embedded Svelte panel and ./macharbor
```
