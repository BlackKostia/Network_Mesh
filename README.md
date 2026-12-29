# Netmost

**All your networks in one window.** Tailscale, Headscale, WireGuard, OpenVPN, ZeroTier and NetBird side by side: several at the same time, with one list of devices, and an easy way to send files and to share only what you choose. For Linux, Windows, macOS and Android, in English and Ukrainian.

[Українською](README.uk.md) · [Website](https://netmost.github.io/) · [Manual](https://netmost.github.io/manual/) · [Try it in your browser](https://netmost.github.io/try/?lang=en) · [Watch the video (80 s)](site/pages/img/demo.en.mp4)

![Map of bridges between networks of different kinds and Docker](site/pages/img/map.en.webp)

The networks in the picture are invented.

## What it is for

- **Home, work and friends at once.** Stay in several networks without switching between them: Tailscale networks under different accounts, Headscale, WireGuard, OpenVPN, ZeroTier and NetBird. Each has one switch and shows its speed, its devices and what goes through it. The network of Tailscale's own app is in the list too. What these networks are and whom each suits: [each in short](https://netmost.github.io/manual/#kinds). Step by step: [several Tailscale accounts](https://netmost.github.io/several-tailscale/), [two VPNs at the same time](https://netmost.github.io/several-vpns/).
- **All devices in one list.** Open the computer at home or the printer at work by its name, in any program. “Find nearby” shows the phones, televisions, printers and cameras in your Wi-Fi.
- **Files without a cloud.** Send photos straight to your phone or another computer in a Tailscale or Headscale network. For everybody else there is a link or a QR code. The file comes from your computer, not from somebody's server.
- **Bridges: share one thing, not the whole network.** Friends can open the films at your home and nothing else. You choose who may use a bridge and for how long, and you see who did.
- **Invitations.** A link or QR code opens one site or service to a guest for an hour, a day or up to a month. The guest installs nothing.
- **One program through a VPN, the rest as usual.** A program for work goes through one VPN, a game through another, and the rest of the computer directly. On Linux and Windows the connections of that program do not get past the rule, also when the VPN drops. Names of sites go through the VPN as well. (On Windows your provider may still see a few that the system itself looks up, or that the program looks for while Netmost is closed.) On macOS it works through a proxy, which some programs ignore.
- **No internet without a VPN.** Choose the VPNs (WireGuard or OpenVPN) through which the computer may reach the internet, and everything else is closed. If the VPN drops, nothing goes out directly, also after a restart and when Netmost is closed. Devices at home stay within reach, and for the Wi-Fi of a hotel you can open the internet for 10 minutes. For Windows and Linux.
- **A VPN for the television and console.** Devices at home that have no VPN app use the VPN of your computer: you type four numbers into them once. If the VPN drops, they stay without internet instead of going directly. With a router that runs OpenWrt there is nothing to type, and a Linux computer can make a Wi-Fi network of its own for them. For Windows and Linux. [How to do it](https://netmost.github.io/manual/#home-vpn).
- **VPNs that come back.** If a VPN breaks off, the program tells you and, on Windows and Linux, turns it on again. It can also watch whether a site or device that matters to you still opens.
- **Pauses of the internet.** Take the internet from a child's phone or console for an hour, until morning or by a timetable, through [your router](#pauses-of-the-internet).
- **Site history.** See the names of the sites that a child's phone opens at home. It is off until you turn it on, and a page in the home network tells the family that it is on. Pages, messages and passwords are not visible. [How it works](https://netmost.github.io/manual/#sites).
- **“Why doesn't it work?”** Write what does not open. The program checks the whole way, names the cause and often offers a button that helps.

There are also a quick window near the clock, modes that switch several networks and bridges with one click, spare ways when a network stops answering, remote desktop and SSH from the list of devices, management of your other computers, statistics for up to 30 days, a map, backup of settings, and help for every kind of network. “Advanced mode” in the settings opens all the more difficult settings at once.

## Install

**Linux** (Ubuntu 22.04+, Linux Mint 21+, Debian, Fedora, openSUSE; x86-64):

    curl -fsSL https://netmost.github.io/install.sh | sh

[The script](site/pages/install.sh) adds a signed package repository, so new versions arrive with the other updates of the system. You can also download the package from [Releases](https://github.com/BlackKostia/Network_Mesh/releases/latest) and install it yourself, for example with `sudo apt install ./network-mesh_*_amd64.deb`. That copy offers new versions in its window.

**Windows 10/11** (64-bit): run `network-mesh-setup-*.exe` from [Releases](https://github.com/BlackKostia/Network_Mesh/releases/latest). It is not signed yet, so SmartScreen may show a warning ([code signing policy](CODE_SIGNING.md)).

**macOS 13 or later** (Apple silicon and Intel): open `network-mesh-*-macos.pkg` from [Releases](https://github.com/BlackKostia/Network_Mesh/releases/latest). It is not signed by Apple, so macOS stops it the first time. Open System Settings → Privacy & Security, press “Open Anyway” at the bottom and enter your password. When macOS asks about devices on your local network, allow it, or bridges to your home network will not work. To remove the program: `sh /Applications/Network_Mesh.app/Contents/Resources/uninstall.sh`

**Android 8 or later**: open `network-mesh-*-android-arm64.apk` from [Releases](https://github.com/BlackKostia/Network_Mesh/releases/latest) on the phone (`arm32` is for old phones). It is not in Google Play, so Android asks whether your browser may install apps. After that the app finds new versions by itself.

**Without a window** (servers, also ARM64): `network-mesh-cli-linux-* serve` prints an address that opens the same interface in a browser. `… service install` keeps it running.

## State of the project

| | |
|---|---|
| Linux | Tested on real networks. This is the main platform. |
| Windows | Complete. Every change is [tested](.github/workflows/check.yml) on real Windows Server 2022 and 2025 with real WireGuard and ZeroTier, but few people have used it at home so far. |
| macOS | New. The installer, the window, “Open devices by name”, bridges, WireGuard (`wg-quick`) and ZeroTier are tested on real Macs by scripts, but nobody has used it daily yet. Bridges to a whole device or a subnet work only for this computer, and WireGuard and OpenVPN are added and changed in their own apps. |
| Android | New. Every change is [tested](.github/workflows/android.yml) on emulated Android 11, 14, 15 and 16 against real servers of every kind, but few people have used it on their phones so far. Each app can go through a network of its own. There is no NetBird yet. How it works: [android](android). |
| Security | No independent audit yet. |

Please [report problems](https://github.com/BlackKostia/Network_Mesh/issues).

## How it works

Every Tailscale network gets its own node inside the program (the `tsnet` library), so the networks do not disturb each other or the official client. Each network sees this computer as a separate device called `network-mesh`. Connecting needs no administrator rights.

Two networks may have a device with the same name or address. Both stay reachable, because each device gets an address of its own on this computer.

There are three ways for programs to reach the devices:

| Way | How | Administrator |
|---|---|---|
| Open devices by name | A virtual adapter gives each device its own lasting address from `198.18.0.0/16`, and the system asks Netmost only about names in your networks. The default route and the routes of other VPNs do not change. | Once |
| In browsers | The system's proxy settings point to a PAC file that covers only your networks and the sites you choose | No |
| Local ports, under “For experienced users” | `127.0.0.1:3390` leads to `pc:3389` | No |

There is also a SOCKS5 and HTTP proxy on `127.0.0.1:11055`, and `ssh -o ProxyCommand="network-mesh nc %h %p" user@nas`.

“Open devices by name” works over IPv4: TCP, UDP and ping. Devices that have only IPv6 in their own network open the same way. On Linux without systemd-resolved, such as Debian, the names of known devices are kept in `/etc/hosts` while the program runs, and the computer's DNS does not change. Without systemd only the addresses work.

A bridge opens a port, a whole device or a subnet, between any kinds of networks: Tailscale, Headscale, WireGuard, OpenVPN, ZeroTier, NetBird, Wi-Fi, Ethernet and Docker. It runs through this computer while the program is running, and works in one direction. In the second network its connections look like connections of this computer, so **everyone whom the first network allows to reach the device `network-mesh` can use it**. Limit that in the access rules of the first network or in the bridge itself, and make sure that the owners of both networks agree.

The mechanisms, with commands to check them: [How it works](https://netmost.github.io/how-it-works/). All the details: [DESIGN.md](DESIGN.md).

### Settings of other VPNs

| | Linux | Windows | macOS |
|---|---|---|---|
| Turn on and off | Yes | Yes | Yes, except Tunnelblick |
| Add and remove WireGuard | Yes | Yes | In its own app |
| Add and remove OpenVPN | Yes | Yes | In its own app |
| Join and leave ZeroTier networks | Yes | Yes | Yes |
| Sign in to NetBird, with the browser or a setup key | Yes | Yes, not tried in a real network yet | Not tried yet |
| Change the settings of WireGuard | Yes | Yes | In its own app |
| Change the settings of OpenVPN | Yes | Yes | In its own app |

On Windows, WireGuard and OpenVPN are built in: nothing else has to be installed, and networks of the official programs keep working. For OpenVPN the app takes the original engine and drivers from OpenVPN's own site and its pages on GitHub, once and against built-in checksums. Only files whose key is on a smart card or in the certificate store of Windows still need the OpenVPN program. Otherwise the VPNs stay connections of the system, so both of them on macOS, and ZeroTier and NetBird everywhere need their own programs. The app checks what is missing when you add a network and offers to install it: through WinGet on Windows, and on Linux from the packages of the system or the maker, checked against a built-in key. On a Mac it opens the maker's page. When you add WireGuard without a file, the program makes the keys itself, and the private one stays on your computer. On Linux and Windows, a change to a running VPN is undone unless you confirm it.

### Pauses of the internet

1. **At home** → **Add a router**. The program tries to recognise the make; you need the password of the router's settings page, not of the Wi-Fi.
2. Press **Pause…** next to a device: 1, 2 or 3 hours, until morning, another time, or until you enable it.
3. **Timetable** next to the router turns off the internet of the group “Children” on the days and hours you choose.

| Router | What it needs | Who ends a pause | Home network during a pause |
|---|---|---|---|
| TP-Link, Mercusys* | A list of blocked devices on the router's page (Archer and similar) | The program | Not available |
| Older TP-Link: TL-WR740N, 840N, 841N, 845N, 940N, Archer C20, C50** | Access Control on the router's page | The program | Works |
| Xiaomi, Redmi* | The standard system MiWiFi | The program | Works |
| MikroTik* | RouterOS 7 with the service www-ssl or www | The router | Works |
| ASUS, Keenetic, FRITZ!Box* | User name and password | The program | Works |
| Linksys* | Velop and models with Smart Wi-Fi (EA, WRT AC) | The program | Works |
| UniFi* | UniFi OS, a local user without two-step sign-in | The program | Not available |
| Netgear* | Access Control turned on | The program | Not available |
| OpenWrt | 22.03 or later, SSH | The router | Works |

\* Trial support: checked only on imitations of the router.
\** Trial support: checked on the real firmware of TL-WR740N, TL-WR841N and TL-WR845N in a virtual router; on the TL-WR845N the pause has worked on a real router too.

The full list of models, and what to do if yours is missing: [Which routers work](https://netmost.github.io/routers/).

**What is already open.** OpenWrt cuts it off at once, over IPv6 too. TL-WR845N and similar older TP-Link models let open connections go on while they are in use, so turn Wi-Fi off and on again on the device when the pause begins. The oldest ones (TL-WR740N) cut them off, judging by their firmware. Neither kind blocks IPv6. MikroTik is asked to cut them off, which has not been checked on a real router. The other makes have not been checked. [More](https://netmost.github.io/routers/#open).

If the program ends the pause, the computer must be on then, or the program does it as soon as it is on. The router can't turn off the mobile internet of a phone. MikroTik, ASUS, Netgear and Linksys get the password unencrypted, inside your network, unless HTTPS is on in the router; many older TP-Link models can't encrypt it at all. Tenda, Netis, Google and most routers from internet providers are not supported yet.

## Your data

Settings and node keys are in `~/.config/network-mesh`, `%AppData%\network-mesh` or `~/Library/Application Support/network-mesh`. Passwords and keys in it are encrypted, and the system of your computer holds the key, so a copy of the folder does not open elsewhere. For another computer, use the backup in the settings; it has no passwords. Auth keys (`tskey-…`) are never written to disk, and statistics hold only amounts of traffic.

Netmost has no account and collects nothing. It asks GitHub for new versions; you can turn that off. Tailscale nodes send diagnostic logs to Tailscale, as the usual client does; the environment variable `TS_NO_LOGS_NO_SUPPORT=true` stops that.

## A similar program

[tailmux](https://growlyx.github.io/tailmux/) also connects several tailnets at once. If that is all you need, look at it too. Netmost adds bridges between networks and control of WireGuard, OpenVPN, ZeroTier and NetBird.

## Development

Lead developer and software engineer: Kostiantyn Nedbailo. The code is written with the help of Claude, an AI assistant by Anthropic.

Additional ideas and help with development: Oleksandr Syzko.

Go, with a window made with [Wails](https://wails.io) and an interface in plain HTML, CSS and JavaScript.

    ./build.sh                    # everything, in dist/
    packaging/macos/build.sh      # the installer for macOS, only on a Mac
    go test ./internal/...        # with two real test networks in one process
    site/build.sh /tmp/site       # the site with the interface to try

[DESIGN.md](DESIGN.md) describes the design and the folders in more detail. To translate the program into one more language: [TRANSLATING.md](TRANSLATING.md). Before you propose support for another program, check its origin: [ORIGIN.md](ORIGIN.md). [packaging/PUBLISHING.md](packaging/PUBLISHING.md) tells how the site and the packages get published.

## License

[GNU GPL v3](LICENSE). Made by Kostiantyn Nedbailo ([BlackKostia](https://github.com/BlackKostia)).

An independent project, not affiliated with Tailscale, WireGuard, OpenVPN, ZeroTier or NetBird. "WireGuard" is a registered trademark of Jason A. Donenfeld. The other names belong to their owners too. The works of others in the program and their licenses are listed under "Settings", "About", and by `network-mesh licenses`.

<sub>Programs of Russian origin are not supported: [the list with sources](ORIGIN.md).</sub>
