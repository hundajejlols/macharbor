# Security

MacHarbor controls containers and machines on your Mac, so please report
security problems privately: use GitHub's "Report a vulnerability" button on the
Security tab of this repository. Do not open a public issue for them.

Please include what you found, how to reproduce it and the version
(`macharbor version`). You will get an answer as soon as possible.

## What MacHarbor protects, and what it does not

MacHarbor is meant for a home network. Its trust model:

- The panel account has the same power as the Mac user running MacHarbor: it can
  mount any host folder into a container and run any Compose file. A problem that
  needs a valid panel login to do that is not a vulnerability; a way to get or
  extend that power without the login is.
- Access is limited to local-network clients (and Tailscale with
  `--allow-tailscale`) by the connection's source address. MacHarbor must not run
  behind a reverse proxy or tunnel that is reachable from the internet, because
  every request would then look local. Use a VPN such as Tailscale for remote
  access.

## Programs that MacHarbor installs

The panel can install only a fixed list: Homebrew, OrbStack, Tailscale, Tart and QEMU.
The browser sends an ID, never an address or a command. Homebrew, Tailscale and Tart
come from their makers; MacHarbor installs them only if they are notarized by Apple and
signed by the expected developer. For the packages that need an administrator, this is
checked again on a copy that only root can change. OrbStack and QEMU come through
Homebrew, which checks their checksums. The Mac password is typed only into the window
that macOS shows on the Mac.

## Server settings of the Mac

The step **Server** changes only a fixed list of macOS settings; the browser sends their
IDs, never a command. What needs an administrator runs as one fixed script after macOS has
asked for the Mac password in its own window. SSH and Screen Sharing let other devices in
your network try to log in with your Mac account, and automatic login lets in whoever has
the Mac in their hands; the page says so before the change. MacHarbor never turns off
FileVault. The values from before the first change are kept in `server-before.json` in the
data folder; undo accepts from it only values that macOS itself uses.

The restart test needs a login to start. Its result is shown without one, because the restart
ends all sessions: the page has a random one-time token, valid for an hour after the Mac is
back, and the result says only which of the listed services run. With FileVault on it also
shows the `ssh user@host` command that unlocks the disk, so it names your Mac account.

## Signed releases

Releases after 0.1.3 include `SHA256SUMS.sig`, an Ed25519 signature of
`SHA256SUMS` made with the project's release key. The public half of that key
is built into MacHarbor. Before an update, from the panel or with
`macharbor update`, replaces anything, MacHarbor checks, in this order, the
signature of `SHA256SUMS`, the checksum of the downloaded binary, and that the
binary reports the version it was published as. If a check fails, or the release
is not signed, nothing changes.

If the release key is ever lost or leaked, a new key ships in a release that
must be installed by hand once (as in the README's quick start); its release
notes will say so.

Releases after 0.6.1 also sign the binaries with the project's own code signing
certificate. macOS uses it to recognize a new version as the same program and
keeps the permissions you gave it. It is not an Apple Developer ID certificate,
and the binaries are not notarized. The certificate's SHA-1 is in
`tools/codesign/certificate.sha1`; `codesign -d -r- macharbor` shows the one a
binary was signed with.
