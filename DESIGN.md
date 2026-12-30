# Netmost: design and details

[Українською](DESIGN.uk.md) · [About the program](README.md)

This tells how the program is built and what experienced users should know. The [manual](https://netmost.github.io/manual/) tells how to use it, and [How it works](https://netmost.github.io/how-it-works/) explains the mechanisms with commands to check them.

“Advanced mode” (“Settings”, “For experienced users”) opens everything that the pages fold under “For experienced users”, shows the form of a bridge with all fields and MAC addresses in lists. It adds no function and takes none away.

## Installation: details

The program used to be called Tailscale Many. The package `network-mesh` replaces the package `tailscale-many` and works with the same data. The command `tailscale-many` still works for old SSH settings. During this one change, bridges that need administrator rights ask for permission once more.

On Windows, the installer adds shortcuts, installs WebView2 if it is missing, and updates the previous version together with its service. Removing the program leaves the data folder (see “Data”).

**Without installation.** Windows: `network-mesh.exe`. Linux: `network-mesh-linux-amd64.tar.gz`, which needs the package `libwebkit2gtk-4.1-0`.

Particular to macOS:

- The red button of the window hides the program. “Quit” in the menu of the icon at the top, or Cmd+Q, ends it.
- “Open devices by name” and bridges with an adapter are kept by a small service, `com.blackkostia.networkmesh.net`. It opens the adapter `utun7213` while the program runs, and removes it with its routes and names when the program is closed. Names go through `/etc/resolver`.
- A bridge with an adapter (“whole device”, “subnet”) works only for “This computer”. Other devices of the network can get one port. The reason: macOS can forward packets only between all of its networks at once.
- Ports below 1024 need no password.
- Other VPNs: connections from System Settings (also those of the WireGuard app), `wg-quick` and ZeroTier can be turned on and off. ZeroTier networks can be added here, while WireGuard and OpenVPN are added and changed in their own apps.

## Tray and starting by itself

Everything is turned on in “Settings”.

- **Hide in the tray when the window closes.** The networks go on working. A click on the icon opens the quick window with networks, modes and pinned devices; on a Mac it is in the menu of the icon. The large window and quitting are there too. On GNOME the tray is shown by the extension AppIndicator; without it, starting the program again brings the window back.
- **Ask before quitting.** Before the program ends, it shows what will stop and what will go on working.
- **Start at login.** The program starts hidden in the tray.
- **Run as a service.** The networks connect together with the system, before anybody signs in, and do not depend on the window. The window then only controls the service.
  - Linux: a systemd service of the user, with `linger` turned on.
  - macOS: the service `com.blackkostia.networkmesh.service` with the rights of an ordinary user. Turning it on and off needs a password.
  - Windows: the service `TailscaleMany` under a restricted account of its own, which can reach only the data folder and the file of the program. Turning it on and off needs the confirmation of an administrator.

If the program is not installed but simply lies in a folder, turn off the service and the start at login before you move or replace the file, and turn them on again afterwards.

On a server without a window: `network-mesh-cli-linux-amd64 service install`, then `… url` prints the address of the interface, and `… service remove` turns the service off.

## How it works

The program runs a separate Tailscale node for each network inside its own process (the library `tsnet`). So the networks do not disturb each other or the official Tailscale client. Each network sees this computer as a separate device called `network-mesh`.

Connecting itself needs no administrator rights. The easiest way to the devices is the mode “Open devices by name” (see below). Ways without administrator rights:

| Way | What for |
|---|---|
| The local proxy `127.0.0.1:11055` (SOCKS5 and HTTP) | Browsers and programs that know proxies. The network is chosen by itself |
| `http://127.0.0.1:11055/proxy.pac` | The same, but only the addresses of your networks go through the proxy |
| A local port, for example `127.0.0.1:3390 → pc:3389` | Remote desktop, databases, anything else over TCP or UDP |
| `ssh -o ProxyCommand="network-mesh nc %h %p" user@nas` | SSH |

The names are the same for all of them, see the list in “Open devices by name”.

## Apps and sites

The page “Apps and sites” decides how the programs of this computer get into your networks. There are four ways, and separately a protection for the case that a VPN drops.

### No internet without a VPN

A switch for Windows and Linux. You choose through which VPNs (WireGuard or OpenVPN) the computer may reach the internet. Everything else is closed: if the VPN drops or is off, sites do not see your real address. The protection also holds when Netmost is closed or the computer has restarted.

The devices of the home network stay within reach. To sign in to the Wi-Fi of a hotel, you can open the internet for 10 minutes. On Linux, turning it on or off, and opening, needs the administrator's password. If you remove Netmost, the protection goes with it.

If Netmost itself breaks, a separate program brings the internet back: “Restore the internet (Netmost)” in the menu of programs. It uses nothing of Netmost, asks for the administrator, and turns the protection off for good, on Windows also for single programs.

### Open devices by name

The devices of all networks open by their names in any program: SSH, RDP, databases, file managers, browsers. Linux asks for the administrator's password once; after that the mode is turned on and off without it.

| Name | What it is |
|---|---|
| `nas.your-net.ts.net` | The full name of a device |
| `nas` | The short name, in the first network of the list that has it |
| `nas.<short name of the network>.tsm` | The device of exactly this network |
| `192.168.1.10.<short name of the network>.tsm` | An address behind a router of this network |

How it is done:

- **Addresses.** Different Tailscale networks may have the same `100.x` addresses, so each device gets its own lasting address on this computer from `198.18.0.0/16` (a range for testing networks, which does not exist on the internet). If this range is taken, another free one is used. The pairs are kept in `addresses.json`.
- **Routes.** Only this range, the subnets of bridges and the networks that you opened yourself go to the adapter `tsmany0`. The default route and the routes of other VPNs do not change. The `ip rule` with priority 5200 holds only for these addresses.
- **Names.** Linux: systemd-resolved sends the program only the questions about the domains of your networks (split DNS). Windows: NRPT rules do the same. If another program keeps these from working, the known names are written into the system file `hosts` for the time being. All other names go to the usual DNS.
- **Names without systemd-resolved** (plain `/etc/resolv.conf`, NetworkManager with dnsmasq, resolvconf, openresolv). The program does not touch the name servers of the computer. The names that it knows go into a marked part at the end of `/etc/hosts`, `*.tsm` and full names. Only root may write there, so systemd starts `network-mesh-names.service` through a socket that only your user can open. The service takes only names in your domains with addresses from the plan that you confirmed. It removes its part when the program ends or crashes, systemd does so if the service itself crashes, and the next start of the system if the power fails.
- **Turning off.** When the mode is off or the program does not run, the adapter is inactive, and the system uses neither its routes nor its DNS. “Remove from the system” deletes everything.

Limits: TCP, UDP and ping. Programs use IPv4 up to the adapter, and the program goes on over IPv6 if a device has nothing else. Without systemd-resolved, names without a dot (`nas`) and names of addresses behind a router do not work, and a new device gets its name within seconds. Without systemd, in a copy that is not installed, or if `/etc/hosts` is a link (NixOS), only addresses work, and the window says so. If the official Tailscale is connected to the same network, it opens the full names of its devices.

### Programs through their own VPN

A program with a rule goes only through the chosen network, and other programs do not notice it. For example, a separate browser for the VPN at work. “Add program” shows the installed programs with their icons and then the networks as cards, each of which says what will go through it. On Windows the rule always holds for the program. On Linux, on a Mac and for browsers, start it with the button “Start”, with the shortcut in the application menu or with the command `network-mesh run "Name" [another command]`.

- **Linux.** The program gets its own network space (user, network and mount namespace) with one adapter, which Netmost holds. No connection can get around the rule, and questions about names go through the chosen network too. It needs no administrator rights. Ubuntu 24.04 and later need the .deb package: it adds an AppArmor profile that permits `userns`.
- **A network of the system (OpenVPN, WireGuard, Wi-Fi).** All connections are bound to its adapter. Without the adapter there is no connection.
- **Tailscale and Headscale.** The addresses of the network go to it, and the rest of the internet goes directly, through an exit node or nowhere, as you choose.
- **Windows.** The rule holds for any program, however it is opened. While there are such rules, all traffic that leaves the computer passes through the virtual adapter `tsmany1`: Netmost asks Windows whose the connection is and passes it on through the right network, and the rest the usual way. Filters of Windows (WFP) keep a program with a rule from going past this adapter, even when Netmost is closed. There is no new driver, the same Wintun does the work. Each new program has to be permitted once. Names are looked up by a service of Windows for all programs alike. So while the app runs and a program has a rule, our service has questions for names of the internet sent to itself (NRPT rules for each top-level domain, at `127.99.77.53`; they are volatile, so a restart removes them). The event tracing of Windows (`Microsoft-Windows-DNS-Client`, event 3006) tells which program has asked for the name. The questions of a program with a rule go to the name servers of its network, or nowhere while that is off, and all others to the usual servers of all adapters, as before. Names without a dot, `.local` and other names at home never come here. If an organization or another program has rules for all names, or Windows asks with encryption (DoH), everything stays as it is and the window says so. An app that hangs loses the questions after a few seconds (`internal/steer/asked_windows.go`, `internal/netsetup/asking_windows.go`, `internal/engine/asking_windows.go`).
- **Browsers on Windows** get a separate profile and a proxy, and look up names through the chosen network. Chrome, Edge and Firefox have been checked on real Windows. A shortcut can be added to the Start menu.
- **Two VPNs that want the same thing** (Linux and Windows). The window “What goes through which VPN” leaves all but one of them to chosen programs. On Linux, a connection of NetworkManager gets `never-default` and no peer routes, and the programs reach its adapter by its name (`internal/vpn/only_linux.go`). All these WireGuard connections share the mark `0x4e4d`, so that none runs inside another. On Windows, WireGuard gets `Table = off`. If two connections have the same own address or port, the second runs in a service with wireguard-go and Wintun: its adapter has a stand-in address, and every packet is rewritten (`cell.go`). The VPN with the rest of the internet is then written as two halves, and filters of ours keep names of sites and IPv6 from going past it (`screen_windows.go`). An OpenVPN connection that gets the address of another VPN is ended and says so: on Windows, only two WireGuard connections of Netmost can share an address. A file of `wg-quick` and the networks of the official WireGuard program cannot be left to programs like this.
- **macOS.** Browsers get a separate profile and a proxy. Other programs get only the variables `HTTP_PROXY` and `HTTPS_PROXY`. Safari does not obey the rules.

Limits: on Linux only IPv4, TCP, UDP and ping. On Windows, programs from Microsoft Store are not supported. Snaps are not supported, except browsers (through the proxy). `sudo` does not work inside.

### In browsers

The devices of the networks and the sites on the list open in the browser by their usual address, without a password. For a site outside the networks, choose the network through which it opens. The rule also holds for subdomains. If the chosen network is not connected, the site does not open, but it does not go another way either. A site can be opened like this for all programs too.

The switch writes the address of `proxy.pac` into the proxy settings of your user (Linux: Cinnamon, GNOME, MATE, KDE; Windows: Internet Options; macOS: the proxy of each connection). Other sites open directly. If the system already has another proxy, the program does not change it. Firefox has to use the “system proxy settings” (which is the default). In other environments, enter `http://127.0.0.1:11055/proxy.pac` in the browser yourself.

An ordinary site that is not in the network itself opens through the exit node of the network. Choose it in the settings of the network; it does not affect other traffic.

Before you remove the program on Linux, turn this switch off.

### Local ports

A port of a device becomes available as `127.0.0.1:port`. This is for programs that take only such an address, or when “Open devices by name” is off. The page has it under “For experienced users”, together with sites through a chosen network.

### A VPN for devices at home

A television or a console gets this computer as its gateway and DNS, and its connections go on through the chosen VPN.

- **Linux.** The service `network-mesh-home` holds the nftables table `network_mesh_home`, a routing table of its own and two rules for packets from the home network. Its way ends in "unreachable", so without the VPN nothing goes out. The DNS queries of the devices go to the server of the VPN.
- **Windows.** The packets go to the adapter for programs, and Netmost carries the connections on, so it has to run. A lasting rule of the Windows filter keeps the devices in when it does not. WireGuard closes all other ways when it takes `0.0.0.0/0`, so that is written as two halves while the VPN is shared. Once a network card passes on packets of others, Windows ignores `IP_UNICAST_IF` for it, so nothing in the app can leave by that card. Therefore the card passes packets on only while there is a way for them, the computer itself uses the shared VPN too, and the servers of VPNs get routes of their own through the router. An address with such a route is closed to the devices as long as the VPN is shared, so ordinary programs never get one, and private addresses don't either, because they may belong to another VPN. Without a VPN, Windows itself passes the packets on to the router, and the service sends the app copies of what chosen devices send to the ports 53 and 443, where the names of sites are. This way is closed while programs have rules of their own, because then everything goes to the app.
- **Through the router (OpenWrt).** The router hands out the computer as gateway and DNS to the chosen devices (`/etc/dnsmasq.conf`, short leases) and drops what they send past it, IPv6 included. These rules are in a table of their own before the firewall, because the firewall hands open connections to its fast path (flow offloading), which goes past all rules. Answers to such devices are dropped too. The first time it does so on trial: a timer in the router itself undoes it after three minutes unless the user presses “Keep”. The program takes everything back before the computer is shut down or sleeps, and sets it again afterwards. After a crash or a power cut the devices wait for the computer without internet. A device whose internet is paused keeps to the router, because only there the pause works.
- **In the router (OpenWrt).** The router gets a WireGuard interface `nmvpn` from the user's file. The packets of the chosen devices get a mark, and a rule sends these into the routing table 5206, which has the VPN and otherwise “unreachable”. Their DNS queries go to the server of the VPN, and the firewall drops everything of theirs that would leave another way, IPv6 included. WireGuard is installed from the packages of OpenWrt if it is missing. The keys are only in the router, and the trial works as above.
- **Own Wi-Fi (Linux).** NetworkManager holds the network (WPA2, 2.4 GHz, method “shared”, no IPv6) and its password, and gives out the addresses. The same service leads its devices to the VPN and catches their DNS queries. When sharing ends, the network goes first, so that nobody in it goes without the VPN.
- **Without a VPN.** The devices can also go through the computer without a VPN, for example for the site history.
- Only IPv4 is shared. In another network, or with another router, sharing waits.
- Not measured yet: whether Windows tells a device about the shorter way through the router (ICMP redirect) while Netmost does not run.

## Bridges

A bridge lets the devices of network A reach something in network B through this computer while the program runs. A and B can be any networks: Tailscale, Headscale, WireGuard, OpenVPN, ZeroTier, Wi-Fi, Ethernet, Docker, virtual machines. “This computer” means all of its networks together with the programs on it.

- **One port** (TCP or UDP): `network-mesh:8000` in A leads to `nas:80` in B. More ports, such as `5000-5010, 27015`, can be added, up to 100 in one bridge. Each of these has the same number on both sides.
- **Whole device** (TCP): any port of `network-mesh` in A leads to the same port of a device in B.
- **Subnet** (TCP): A gets a route, for example to `192.168.1.0/24` behind B. The route has to be approved in the admin console of network A, and Linux clients need `--accept-routes`.

If A is a network of the computer:

| Bridge | How it works | Administrator rights |
|---|---|---|
| One port | A port of this computer in the chosen network | Only on Linux for ports below 1024 |
| Whole device | The device gets an address of its own, for example `10.213.77.2`, with all TCP and UDP ports | Yes |
| Subnet | The addresses of the subnet open directly, TCP and UDP | Yes |

The system asks for the password once, when a bridge appears that needs something new. The rights do not go to the program but to a short helper run: it makes the adapter `tsmany0`, routes and iptables rules. The unit `tailscale-many-net.service` restores them after a restart. Without a window, `network-mesh permit` does the same. When bridges have been deleted, the page “Access for others” offers to remove what is left over.

For other devices of network A (not only this computer) to get to the address of the bridge, they need a route through this computer. Docker and virtual machines usually have one already.

On Windows this needs the installed program (not the single file). The adapter is kept by a small service, `NetworkMeshNet`; the driver [Wintun](https://www.wintun.net/) is downloaded once from its maker's site and compared with a checksum.

A new bridge asks three questions: which device, what on it, and for whom. “Open the form with all fields” leads to the rest, and in the advanced mode that form opens at once. “Make a copy” starts a bridge from another one.

A bridge works in one direction; for the way back, create a second one.

**Security.** Everybody whom the access rules (ACL) of network A let connect to the device `network-mesh` can use the bridge. In network B such connections look like connections of this computer, so the rules of B cannot tell who is behind them. Limit access in the ACL of network A, and make sure that the owners of both networks agree.

Access to a bridge can be limited to chosen devices and addresses, or in time (1–24 hours, or until a chosen date and time). “Log” next to a bridge shows the last 200 connections, refused ones too; it is kept only in memory.

### Invitations

A link or a QR code opens one service to a guest for a time from an hour to a month (“Access for others” → “Invitations”). The guest installs nothing.

- **A site** is passed through the program (a reverse proxy). The link holds a random key; after that a cookie recognises the guest, so the key does not stay in the addresses of pages.
- **Another service** (SSH, RDP, a database) gets a port of its own, open only to the address of the guest who pressed “Open”.
- When the time is up, all connections of the guest are closed.
- With Tailscale and Headscale the way is encrypted. From Wi-Fi or Ethernet it is ordinary HTTP. Guests from the internet come in through Tailscale Funnel, which has to be allowed in the admin console.

### Several computers

From one window you can manage the networks and bridges on your other computers (“Settings” → “Several computers”). A program that allows it listens on port 41230, only inside the chosen Tailscale or Headscale network.

- The first access takes a code of eight digits: 10 minutes, once, up to five tries. On a server without a screen, `network-mesh share NETWORK` shows it.
- After that, both a random key and the same device of the network (by the lasting ID of its node) are needed. The managed computer keeps only a hash of the key, and keys do not get into a backup.
- From afar it is not possible to start programs, create invitations, read the backup, change settings, or turn off the network through which the computer is managed.

## Other features

- **Overview**: what works, what needs attention, and the main switches.
- **Map** on the page “Access for others”: networks, devices and bridges in one picture.
- **Statistics**: speed and amount for 5 minutes, an hour, a day and 30 days. For Tailscale networks the node itself counts, separately for each device, including the service packets of WireGuard. The program counts bridges and ports, and WireGuard, OpenVPN, ZeroTier and Wi-Fi are counted by the network adapter (`/sys/class/net`, on Windows `GetIfTable2Ex`). The history is in `stats.json` in the data folder and holds only amounts. Contents and addresses are not recorded. Delay and path are known only for Tailscale devices.
- **When a VPN breaks off**: `internal/watch` decides, the window acts. Why a VPN is off comes from NetworkManager's signals or from the exit code of a Windows service, so that one that somebody has turned off stays off. It is turned on again after 2, 5, 15, 30, 60 and 120 seconds and then every 5 minutes, only where no password or permission is asked. On Windows, turning WireGuard off removes its service, but so does a start that fails. So once the program has tried to turn a lost network on, it goes on trying even if another program removes that service. **Leave it off** on the page of the network ends it. WireGuard counts as silent if it has sent but received nothing for a minute, OpenVPN if its server no longer answers pings that it answered before. A silent VPN is never restarted by itself, because the internet would go directly meanwhile. `internal/engine/watches.go` checks what has to open.
- **“Why doesn't it work?”** goes the way to a site, a device or an address, names the cause and offers a fix. “Check everything” does the same for all that is on.
- **Files**: in Tailscale and Headscale networks a file goes straight to your device, also to a phone with the official app (Taildrop). For other networks the program makes a link or a QR code and hands out the file itself while it runs.
- **The network of the official Tailscale program** is in the list, marked “System”. It can be turned on and off, and all other settings stay in Tailscale's own program.
- **Modes**: with one click they turn on the chosen networks, bridges, sites and ports, and turn off the others. They are also in the tray menu.
- **Connect** next to a device: SSH or remote desktop through a temporary port on `127.0.0.1`, which closes after two minutes without connections. For remote desktop, Linux needs freerdp or Remmina, and a Mac the Windows App. On Windows, the page “Settings” shows whether the desktop of this computer can be opened, and can set that up (Windows Home does not accept such connections).
- **Notifications** when a network or a bridge has dropped, a sign-in is needed or a key ends soon.
- **Backup** in the settings: everything except the sign-ins to networks.
- **WireGuard, OpenVPN and ZeroTier** stand in the list “Networks” next to Tailscale and Headscale: the program turns them on, adds them from a file or from settings, and sites, ports and “Connect” lead through the chosen network (`SO_BINDTODEVICE`, the DNS of this network). They stay connections of the system itself. Linux: through NetworkManager or systemd, where all settings are changed too. Windows: WireGuard and OpenVPN are built in (for OpenVPN the program takes the real engine `openvpn.exe` and its drivers from the official site and its pages on GitHub, with fixed checksums), and ZeroTier works through its own program and service; WireGuard and OpenVPN networks are added, changed and removed here. If there is no WireGuard file, the program makes the keys itself, and the private one stays on the computer.
- **WireGuard on Windows** (`internal/vpn/*_windows.go`): each network has a service `NetworkMeshWireGuard$name`, in which `network-mesh.exe` runs the official WireGuard library. The WireGuardNT driver is downloaded once from its maker's site and compared with a checksum. The files of the networks are encrypted for the system account and lie in `C:\Program Files\Network_Mesh\WireGuard`. While you change settings, a temporary service works for this network only, which brings back the previous settings if the change is not confirmed. Networks of the official WireGuard program stay in it. `TestRealOwnWireGuard` checks all this on a Windows without the WireGuard program
- **One permission on Windows** (`internal/elevate/quiet*.go`): the installer registers the service `NetworkMeshQuiet`. When the program needs the administrator's part, the service starts it with the full rights of the same user, if that user is an administrator of this computer, the program lies in its own folder and the action is in the list `elevate.Quiet`. Everything else asks as before: WireGuard keys, removing a network of another program, remote desktop, the background service. If the rules of the computer demand a password from administrators, the service does nothing. Without work it ends after two minutes. `TestRealQuiet` checks this on a Windows that asks for confirmations
- **NetBird** (`internal/netbird`) is controlled with its own command `netbird`: `netbird status --json` gives its state and devices, and the switch runs `up` and `down`. The key is passed in an environment variable, so that other users do not see it. The administrator's password is needed only to turn off the connection of another user. `TestRealNetBird` checks this with the real NetBird service and a server of its own
- **Programs for networks** (`internal/vpn/need*.go`): `Find` tells which program is missing (`needs`), and `Provide` installs it. On Windows, WinGet does that as the user; on Linux, the administrator's part `helper vpn install` takes only the name of a kind of network. For Debian, Ubuntu and Mint, the repositories of ZeroTier and NetBird are added with the keys from `internal/vpn/keys`, and removed again after a failure. A file in `/etc/apt/preferences.d` allows them only their own packages. On a Mac, the page of the program opens. `TestRealProvide` checks this on real systems
- **“Find nearby”** (`internal/engine/nearby.go`, `ask.go`, `clues.go`) works only on demand: an empty packet to each address of a small network of your own, then questions over mDNS, UPnP, WS-Discovery and NetBIOS, and an attempt to connect to a few ports. Devices that keep silent, such as phones with a dark screen, are asked again, and the router is asked for names too. “Find out why” explains why a certain phone is not visible. The type is decided by the weight of the signs; without a direct answer of the device it stays a guess. The maker comes from the table of IEEE (`internal/maker`, built from Wireshark, GPL-2.0-or-later).
- **Pauses of the internet** (`internal/router`, `internal/engine/routers.go`): the program signs in to the user's router and puts the device on the router's own block list. TP-Link and Mercusys, Xiaomi, ASUS, Keenetic, Netgear, FRITZ!Box, Linksys and UniFi are controlled as their settings page does it, MikroTik through REST, OpenWrt through SSH and fw4 rules. MikroTik and OpenWrt end a pause themselves, the program ends the others. `Traits` in `router.go` says for each kind whether open connections outlive the start of a pause (`Holds`), whether IPv6 gets past it (`IPv4`) and where nobody has checked (`Unproven`); [the list of routers](https://netmost.github.io/routers/) says the same for people. The password is sent only to a router with the same hardware address that it had when it was added. If the router answered over HTTPS or SSH, the program remembers its key and no longer sends the password unencrypted or to another key. MikroTik, ASUS, Netgear, Linksys and older TP-Link models without HTTPS get the password in clear text (or as plain MD5) inside the home network. While the page “At home” or “Devices” is open, the program checks the internet of the router itself: a TCP connection to 1.1.1.1, 8.8.8.8 or 9.9.9.9, port 443, at most every 5 minutes (more often during an outage). It goes past any VPN on purpose, so these servers see the user's own address. OpenWrt 22.03 and 24.10 have been checked on the real system (`TestOpenWrt`), older TP-Link models on their real firmware in QEMU (`TestRealTPCGI`, `TestRealTPRpm`), and the others on imitations that were compared with open libraries where there are any.
- **Rules by MAC or IP** (`internal/engine/routerrules.go`): the program puts a device on the same block list of the router and leaves it there until the rule is turned off. The router blocks by the MAC. For a rule with an IP address the program looks which device has it: every five minutes in the first hour after a change of the rules or a start, then once an hour, since many routers sign their owner out each time. A device that the router has not seen yet waits for that moment.
- **Site history** (`internal/sites`, `internal/engine/visits.go`): the names come from DNS questions and from the beginning of TLS and QUIC connections of devices that go through this computer, or from the journal of the router (dnsmasq on OpenWrt, the DNS log of MikroTik, the web history of ASUS). They are written into `visits.json`, which is in no backup, and only while a page in the home network says so.
- **Updates**: a few times a day the program looks at the latest release on GitHub, shows the button “Install”, checks the digital signature of the release and starts the usual installation. Linux and the Mac need the administrator's password. It can be turned off in the settings. It works for the installed program.
- **Help** in every language of the program, inside it.

## Data

`~/.config/network-mesh`, `%AppData%\network-mesh` or `~/Library/Application Support/network-mesh`. If the program was installed when it was still Tailscale Many, the folder is still called `tailscale-many`. It holds the keys of the nodes and the passwords of the routers that you added, encrypted (`internal/vault`, XChaCha20-Poly1305). The key is random, one for each folder, and the system holds it: DPAPI on Windows, the Keychain on a Mac, the Secret Service (GNOME Keyring, KWallet) on Linux, the Keystore on Android. For the background service, which starts before anyone signs in, the key is also in a place of the computer: DPAPI of the machine in a protected folder, the System keychain, or `systemd-creds` with the key of the host. In the System keychain lies only one half of the key, since any account can ask Apple's tool for such an entry; the other half is in a file that only root reads. Removing the program removes these keys on a Mac and on Fedora, and `apt purge` does on Debian and Ubuntu. Those places don't protect from whoever has the whole disk; encryption of the disk does. A program that runs in the user's own name can often ask the system for the key too. Without a place for the key nothing new is written: the secret stays in memory and the window says so. What versions before 0.30 wrote in plain text is encrypted at the first start, read back, and only then deleted. A copy of the folder does not open on another computer; a backup from the settings has no passwords and works everywhere. Not encrypted by the program: `serve.json` with the address and one-time token of the running service, `visits.json` with the site history if you turned it on (only your account can read the file), and what WireGuard, OpenVPN, ZeroTier, NetBird and NetworkManager keep themselves. The log of the program is next to them (`window.log` or `service.log`, up to 1 MB and one previous file). If the settings file is damaged, the program takes the last good copy and leaves the old file beside it. Auth keys (`tskey-…`) are never written to disk. Like the usual client, the nodes send diagnostic logs to the company Tailscale; the variable `TS_NO_LOGS_NO_SUPPORT=true` turns that off.

## Development

Code and releases: https://github.com/BlackKostia/Network_Mesh. For a new release: raise the version in `wails.json` and `main.go`, describe it in `CHANGELOG.md` and `CHANGELOG.en.md` (the program itself shows them too, as “What's new”), and then press “Run workflow” on the page [Actions → Release](https://github.com/BlackKostia/Network_Mesh/actions/workflows/release.yml). The workflow checks, builds and publishes the version, and installed programs find it themselves.

The workflow [Actions → Check](https://github.com/BlackKostia/Network_Mesh/actions/workflows/check.yml) installs the program on real Windows and Linux and checks networks for all programs, bridges, the service, the window, WireGuard and ZeroTier. [macOS](.github/workflows/macos.yml) does the same for a Mac, [Android](.github/workflows/android.yml) for phones, and [Packages](.github/workflows/packages.yml) checks the packages and the demo on the site.

    ./build.sh                                      # everything, in dist/
    packaging/macos/build.sh                        # the installer for macOS, only on a Mac
    go test ./internal/...                          # two real test networks in one process
    go test ./internal/engine -run TestLab -lab -v  # the same networks, to try things by hand

- `internal/config` — the settings file and its checks
- `internal/lang` — the languages of the program
- `internal/engine` — nodes, bridges, local ports, the proxy, addresses and names for all programs
- `internal/api` — the JSON API between the interface and the engine
- `internal/vpn`, `internal/zt`, `internal/netbird` — WireGuard, OpenVPN, ZeroTier, NetBird and the official Tailscale
- `internal/programs` — programs with a network of their own
- `internal/watch` — VPNs that break off, and their return
- `internal/lock` — “No internet without a VPN”
- `internal/rescue`, `rescue`, `packaging/deb/restore-internet` — “Restore the internet”, when Netmost itself is broken
- `internal/home` — a VPN for devices at home
- `internal/steer` — connections of single programs on Windows
- `internal/ovpn` — OpenVPN built into the Windows version
- `internal/router` — routers for pauses of the internet
- `internal/pocket`, `android` — the engine and the app for Android
- `internal/update` — new versions and the check of their signature
- `internal/elevate` — starts the administrator's part
- `internal/netsetup` — changes to the system that need administrator rights
- `internal/sysproxy` — the proxy settings of the system for browsers
- `internal/autostart` — the start at login and the service
- `packaging` — .deb and .rpm packages, installers for Windows and macOS, repositories and winget. How to publish them: [PUBLISHING.md](packaging/PUBLISHING.md)
- `site` — the site, the video and the invented computer with which the interface runs right in a browser
- `ui` — the interface (plain HTML, CSS and JS)

Languages of the program, the site and the descriptions: [TRANSLATING.md](TRANSLATING.md). After a change of dependencies, `go generate ./internal/notices` updates the list of the works of others.
