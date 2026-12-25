# Updating & rollback

MacHarbor never updates itself automatically. You trigger every update from the
panel or the terminal. Both paths verify the release's Ed25519 signature and
SHA-256 checksum before replacing the binary, and keep the previous version as
`macharbor.old`. Running containers and Linux machines are not interrupted.

## Updating in the panel

When a newer release is available, a badge appears next to the version in the
top bar:

1. Click the badge to read the release notes.
2. Click **Update** to download, verify, and install the new binary. The old
   version continues running until you choose to restart.
3. Click **Restart** when ready. Restarting signs out active sessions, closes
   open consoles, and cancels any workload currently being created.

## Updating in the terminal

```sh
~/macharbor/macharbor update
```

This displays what changed and asks for confirmation before downloading. After
installation, restart MacHarbor using the command printed at the end.

| Command | Behavior |
| --- | --- |
| `macharbor update` | Download, verify, and install the latest release after a yes/no prompt. |
| `macharbor update --check` | Check for a newer release without installing (exit code `10` if available, `0` if current, `1` on error). |
| `macharbor update --rollback` | Restore the previous version kept as `macharbor.old`. |

Pass `--yes` to skip the prompt in scripts. Starting the server with
`serve --no-update-check` disables the daily GitHub check and the panel's
**Update** button; `macharbor update` still works manually.

## Rolling back

If the panel does not come back after an update, inspect the log
(`~/macharbor/macharbor.log` when running via `launchd`), roll back on the Mac,
and start MacHarbor again:

```sh
~/macharbor/macharbor update --rollback
```

## Upgrading from 0.1.3 or older

Versions 0.1.3 and older do not include the `update` command. Download the
latest release manually following the [Quick start](../README.md#quick-start),
replace the binary, and restart MacHarbor.
