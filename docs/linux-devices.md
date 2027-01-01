# Linux devices, such as a Raspberry Pi

Manage the containers of a Raspberry Pi or another Linux computer from the
MacHarbor panel on your Mac. The device runs only a small service in the
background, without a panel of its own.

## What you need

- MacHarbor 0.9.0 or newer on a Mac in the same home network
- A 64-bit Linux with systemd, such as DietPi, Raspberry Pi OS (64-bit) or Debian,
  on an ARM64 or x86-64 processor

## Install

Run this on the device:

```sh
curl -fsSL https://github.com/hundajejlols/macharbor/releases/latest/download/macharbor-linux-install.sh | sudo sh -s -- --with-docker
```

`--with-docker` installs Docker and Docker Compose if they are missing. Without it,
the script stops and changes nothing when it does not find them.

The script checks the signature of the release before it installs the service. At
the end it shows an address and a code. In the panel choose **Add device** and
enter both. The code works once, for 10 minutes.

The first time, macOS asks on the Mac's own screen if MacHarbor may find devices on
your local network. Choose **Allow**. If the panel cannot reach the device, check
**System Settings > Privacy & Security > Local Network** and turn on **macharbor**.

## In the panel

- The device and its apps are in the list on the left, under the Mac.
- You can start, stop, restart, create and delete containers and Compose projects,
  read logs and open a console. A console asks for your panel login.
- The App library and backups work only for the Mac so far.
- If the memory of apps says "Not measured", the system does not count it for
  containers. This is how a Raspberry Pi comes. Everything else works.
- **Open** uses the address of the device, so it works in its own network, not
  over Tailscale to the Mac.
- **Remove device** disconnects it. Its apps stay there and keep running.

## Everyday commands

| Task | Command on the device |
| --- | --- |
| Show a new code | `sudo macharbor-agent pair` |
| Status | `sudo macharbor-agent status` |
| Disconnect the panel | `sudo macharbor-agent unpair` |
| Log | `journalctl -u macharbor-agent` |
| Update | Run the install command again; the panel stays connected |

## Remove

```sh
curl -fsSL https://github.com/hundajejlols/macharbor/releases/latest/download/macharbor-linux-uninstall.sh | sudo sh
```

Containers keep running. Add `-s -- --purge` at the end to delete the data of the
service too, including the Compose files of projects made from the panel.

## Security

- The service can use Docker, which is as much as being root on the device. So can
  the panel you connect it to.
- It accepts only that one panel, checked by certificate on every connection.
- It answers on port 8444, only in the local network. Do not forward this port to
  the internet.
