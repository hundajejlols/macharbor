# Frequently asked questions

## How do I set up a headless Mac mini as a home server?

1. Install [OrbStack](https://orbstack.dev) to run containers and Linux
   machines.
2. Install MacHarbor following the [Quick start](../README.md#quick-start) and
   finish the first-run setup from another computer on your network.
3. Enable **Start at login** and configure automatic login, power recovery, and
   sleep prevention using the [Headless Mac mini guide](headless-setup.md).

Once configured, you can disconnect the monitor, keyboard, and mouse and manage
everything from a browser on your laptop or phone.

## Is there a Proxmox for macOS?

Proxmox VE is a Linux-based operating system and does not run on macOS.
MacHarbor brings a Proxmox-style workflow to a Mac without replacing macOS: a
single numbered list of workloads (`100`, `101`, …), live resource charts,
built-in backups, and an in-browser Shell and Console. Full virtual machines
(Tart and QEMU) are on the [roadmap](../README.md#roadmap).

## Can I run Docker containers and Compose projects?

Yes — anything OrbStack runs. Create a container from an image with guided port,
folder, and environment fields, or paste a `compose.yaml`. Existing OrbStack
containers and Linux machines appear automatically.

## Does it only work on a Mac mini?

No. MacHarbor is tailored for a headless Mac mini sitting on a shelf, but it
runs on any Apple Silicon or Intel Mac that supports OrbStack (Mac Studio, iMac,
MacBook). Because the host needs to stay awake and logged in, a desktop Mac is
the easiest fit for always-on services.

## Can I reach the panel away from home?

Yes, over [Tailscale](https://tailscale.com) (enable it during first-run setup
or pass `--allow-tailscale`), or through another VPN into your home network. Do
not expose the panel to the public internet or place it behind a public reverse
proxy; see [Security](../README.md#security).

## Is MacHarbor free?

MacHarbor is free and open source under the [MIT license](../LICENSE). OrbStack
is a separate product: free for personal, non-commercial use and
[paid for commercial use](https://orbstack.dev/pricing).
