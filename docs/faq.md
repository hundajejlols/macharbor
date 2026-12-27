# Frequently asked questions

## How do I set up a headless Mac mini as a home server?

1. Install MacHarbor following the [Quick start](../README.md#quick-start) and
   open the first-run setup from another computer on your network.
2. In the step **Server**, choose **Express**: no sleep, power recovery, SSH,
   Screen Sharing and automatic login. See the
   [Headless Mac mini guide](headless-setup.md).
3. In the step **Programs**, install Homebrew and [OrbStack](https://orbstack.dev),
   which runs containers and Linux machines. Keep **Start at login** on.

Once configured, you can disconnect the monitor, keyboard, and mouse and manage
everything from a browser on your laptop or phone.

## Is there a Proxmox for macOS?

Proxmox VE is a Linux-based operating system and does not run on macOS.
MacHarbor brings a Proxmox-style workflow to a Mac without replacing macOS: a
single numbered list of workloads (`100`, `101`, …), live resource charts,
built-in backups, an in-browser Shell and Console, and full virtual machines
powered by Tart or QEMU with an in-browser display.

## How do I run full virtual machines with Tart?

On Apple Silicon Macs, install [Tart](https://tart.run): click the name of your Mac
in the panel, then **Programs** and **Download**.

MacHarbor detects Tart automatically without needing a restart or root
privileges. Use **+ New -> Virtual machine** to create Linux or macOS VMs with
NAT or bridged networking, then open their graphical desktop directly in the
browser from the **Display** tab. Existing OrbStack containers and Linux
machines continue to work normally whether or not Tart is installed.

## How do I install a system from an ISO file?

Install QEMU: click the name of your Mac in the panel, then **Programs** and
**Download**. With Homebrew in a terminal it is `brew install qemu`.

Then choose **+ New -> Virtual machine**, pick **QEMU** and upload an installer
(`.iso`) or a ready disk image (`.qcow2`, `.img`, `.raw`). The system must be
built for ARM64 (aarch64). Install it from the **Display** tab, then use
**Eject** on the page of the machine.

With NAT, a QEMU machine can reach the internet, but other devices and the Mac
cannot connect to it. For an address of its own on your network, run
[socket_vmnet](https://github.com/lima-vm/socket_vmnet) as a service in bridged
mode for your network interface, with a socket such as
`/var/run/socket_vmnet.bridged.en0`. The default service that
Homebrew starts runs in shared mode and is not enough.

## Can virtual machines start together with the Mac?

Yes. Turn on **Start with this Mac** when you create a machine, or later on its
page. MacHarbor starts these machines once after each restart of the Mac, so it
must itself start at login. A machine that you stop stays off until then.

## How do I install Jellyfin, Immich or Nextcloud on a Mac?

Click the shop icon in the top bar of the panel, pick the app and click
**Install**. Some apps ask one question, such as the folder with your films.
MacHarbor downloads the app, starts it, checks that it answers and shows its
address. OrbStack must be installed and running. For Nextcloud and Paperless-ngx
MacHarbor makes the first password and shows it on the page of the app in the
library.

Anything that is not in the library can still run as a container or a Compose
project.

## Why does the browser say that the connection is not private?

The connection is encrypted, but MacHarbor signs its own certificate, so the
browser cannot check who made it. Accept it once for each address: in Safari
**Show Details**, then **visit this website**; in Chrome **Advanced**, then
**Proceed**. Do this only for the address of your own Mac.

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

Yes, over [Tailscale](https://tailscale.com) (enable it during first-run setup, in **Settings**,
or pass `--allow-tailscale`), or through another VPN into your home network. Do
not expose the panel to the public internet or place it behind a public reverse
proxy; see [Security](../README.md#security).

## Is MacHarbor free?

MacHarbor is free and open source under the [MIT license](../LICENSE). OrbStack
is a separate product: free for personal, non-commercial use and
[paid for commercial use](https://orbstack.dev/pricing).
