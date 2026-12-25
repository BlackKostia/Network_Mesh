# Code signing policy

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
- **Updates.** The installed program asks GitHub for the latest release. This can be turned off in the settings.
- **The Wintun driver.** On Windows, the first feature that needs a network adapter downloads it from [wintun.net](https://www.wintun.net) and compares its checksum.
- **WebView2.** If Windows does not have it, the installer gets it from Microsoft.

## Changes to the system

Changes that need administrator rights are made only after the system's own confirmation. The uninstaller removes the services, the network adapter, the firewall rule and the name rules. The user's own data folder stays.

## Reporting a problem

Please [open an issue](https://github.com/BlackKostia/Network_Mesh/issues) if a signed file looks wrong or does something this page does not mention.
