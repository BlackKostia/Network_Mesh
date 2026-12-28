# Netmost for Android

[Українською](README.uk.md)

Android allows one VPN at a time. The app takes that place and keeps several networks inside it: Tailscale and Headscale accounts, WireGuard, OpenVPN and ZeroTier, all on at once. Android 8.0 or newer.

## How it works

- `internal/pocket` is the engine. The connections of the phone's programs end in a small network stack (gVisor) and go on through the network that owns the address. Every network has a stack of its own, so the same address may exist in several of them.
- Every device has an address from 198.18.0.0/16 and a name such as `nas.home.tsm` that always lead to it. Our name server answers for them and asks the servers of each network about its own domains.
- While a network is away, its addresses stay with the app and lead nowhere. They never use the plain internet. The same goes for the network that is chosen for the whole internet.
- `app/src/main/java` is the thin Android side: the VPN service, the tile, the notification. The pages are in `app/src/main/assets/ui`.

- A program can have a network of its own for the internet (`internal/pocket/apps.go`). Every connection is asked about: Android 10 and later tell its owner (`getConnectionOwnerUid`), before that the lists in `/proc/net` do. While the network of the program is away, or nobody knows whose the connection is, it is refused. A rule brings all internet of the phone through the app, because Android knows only one set of routes for all; what has no rule goes on directly from here.
- Names are asked in the network of the program too: Android says for which program its resolver asks. A phone that does not say so asks the usual servers.
- Limits: notifications and downloads made by Android itself have no rule. Pings of a program with a rule are not answered. Nothing holds when the app is not running, unless Android's own "Block connections without VPN" is on.

## Build

You need Go, a JDK 17 or newer, and the Android SDK with NDK 27.

```sh
ANDROID_NDK_HOME=… ./build-core.sh        # the engine, for all processors
./gradlew assembleDebug                   # the app, with .test in its package name
```

`check/check.sh APK` runs real servers of every kind on the computer and drives the app on the Android that `adb` reaches. `.github/workflows/android.yml` does it on emulated phones.

## Releases

`.github/workflows/release.yml` builds the app with the PC versions and puts it into the same release. `release.sh` signs it: the key is `SIGNING_KEY`, and the certificate is made from it, the same each time, because Android takes an update only with the certificate of the installed app. The version is the one in `wails.json`.

The app looks for a new version once a day and checks the signature of the release (`internal/update`). The browser downloads the file, and Android installs it only if it has the certificate of the installed app. The app has no permission to install packages: Play Protect distrusts that in an app from outside of Google Play. It called the file of 0.27.0 for arm64 harmful, and no other file with the same code.

AmneziaWG is not planned: see [ORIGIN.md](../ORIGIN.md).

## Not done yet

- OpenVPN with TAP, a proxy, PKCS#12 keys, a key with a password or a one-time code, ZeroTier with browser sign-in.
