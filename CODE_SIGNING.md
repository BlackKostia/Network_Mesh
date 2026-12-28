# Code signing policy

[Українською](CODE_SIGNING.uk.md)

**The Windows releases are not signed yet.** We are preparing an application to SignPath Foundation. Once it is accepted, releases will be signed as follows: free code signing provided by [SignPath.io](https://about.signpath.io), certificate by [SignPath Foundation](https://signpath.org).

## What is signed

Only the installer and the programs that the [Release](.github/workflows/release.yml) workflow builds from this repository, on machines of GitHub. Nothing is built or changed by hand. Every signing request is approved by a person.

## Roles

- Committers and reviewers: [BlackKostia](https://github.com/BlackKostia)
- Approvers: [BlackKostia](https://github.com/BlackKostia)

Changes from anybody else are reviewed before they are merged.

## Privacy

The program has no accounts, advertising or usage statistics of its own, and its developer receives nothing from it. It connects to other systems only for this:

- **The networks you add.** Each one talks to its control server (Tailscale, or the Headscale server you enter), to relays and to your devices. The Tailscale library also sends diagnostic logs to Tailscale, as the official client does. The variable `TS_NO_LOGS_NO_SUPPORT=true` turns that off. See the [privacy policy of Tailscale](https://tailscale.com/privacy-policy).
- **Saved passwords and keys** stay on your computer. They are encrypted, and your system holds the key (DPAPI, the Keychain, the Secret Service or the Keystore). This protects copies of the files, not from a program that runs in your own name, nor, with the background service, from whoever has the whole unencrypted disk.
- **Your router and the devices at home.** Only if you add your router, or press “Find nearby”. Nothing of it leaves your network.
- **Site history.** Only if you turn it on in your home network. The names of sites that the chosen devices open are written down on this computer only, and are deleted after 1, 7 or 30 days, or at once when it is turned off. A page in the home network says that it is on; without that page nothing is written down.
- **Is there internet?** When you press the button on the page “Why doesn't it work?”, the program may try to connect to well-known name servers (1.1.1.1, 8.8.8.8 and 9.9.9.9). It does the same every few minutes while the page “At home” or “Devices” is open and your router has been added, to see whether the router has internet; that check goes past your VPN, so these servers see your own address. It sends them nothing else.
- **Names of sites.** If a VPN for a program or for devices at home has no name server of its own, the names are asked through that VPN from the public servers 9.9.9.9 and 1.1.1.1.
- **What has to open.** Only if you add a site or device there: the program checks every few minutes whether it opens.
- **Updates.** The installed program asks GitHub for the latest release. This can be turned off in the settings.
- **The Wintun driver.** On Windows, the first feature that needs a network adapter downloads it from [wintun.net](https://www.wintun.net) and compares its checksum.
- **The WireGuard driver.** On Windows, the first WireGuard network that is added downloads it from [wireguard.com](https://download.wireguard.com/wireguard-nt/) and compares its checksum.
- **OpenVPN.** On Windows, the first OpenVPN network that is added downloads the engine and its drivers from [openvpn.org](https://swupdate.openvpn.org/community/releases/) and from [OpenVPN's pages on GitHub](https://github.com/OpenVPN), and compares their checksums.
- **Programs that a network needs.** Only if you press “Download and install”: ZeroTier, NetBird and, on Linux, the OpenVPN part of the system come from their makers or from the repositories of the system.
- **WebView2.** If Windows does not have it, the installer gets it from Microsoft.

## Changes to the system

Changes that need administrator rights are made only after the system's own confirmation. On Windows, the confirmation of the installation is enough for most of them: a service of the program then makes a fixed list of changes for users who are administrators of the computer. Showing keys, removing a network of another program, turning on remote desktop and the background service still ask. If another program keeps Windows from finding the names of your devices, Netmost writes these names into the system file `hosts` for the time being. Remote desktop is turned on only if you press the button for it, which first shows what will change. “No internet without a VPN” adds rules to the system's firewall that stay after a restart, until you turn it off. The uninstaller removes the services, the network adapter, the firewall rules and the name rules. The user's own data folder stays.

## Reporting a problem

Please [open an issue](https://github.com/BlackKostia/Network_Mesh/issues) if a signed file looks wrong or does something this page does not mention.
