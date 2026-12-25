# Network_Mesh for Android

Android allows one VPN at a time. The app takes that place and keeps several networks inside it: Tailscale and Headscale accounts, WireGuard, OpenVPN and ZeroTier, all on at once. Android 8.0 or newer.

## How it works

- `internal/pocket` is the engine. The connections of the phone's programs end in a small network stack (gVisor) and go on through the network that owns the address. Every network has a stack of its own, so the same address may exist in several of them.
- Every device has an address from 198.18.0.0/16 and a name such as `nas.home.tsm` that always lead to it. Our name server answers for them and asks the servers of each network about its own domains.
- While a network is away, its addresses stay with the app and lead nowhere. They never use the plain internet. The same goes for the network that is chosen for the whole internet.
- `app/src/main/java` is the thin Android side: the VPN service, the tile, the notification. The pages are in `app/src/main/assets/ui`.

## Build

You need Go, a JDK 17 or newer, and the Android SDK with NDK 27.

```sh
ANDROID_NDK_HOME=… ./build-core.sh        # the engine, for all processors
./gradlew assembleDebug                   # the app, with .test in its package name
```

`check/check.sh APK` runs real servers of every kind on the computer and drives the app on the Android that `adb` reaches. `.github/workflows/android.yml` does it on emulated phones.

## Not done yet

- AmneziaWG, OpenVPN with TAP, a proxy or PKCS#12 keys, ZeroTier with browser sign-in.
- Different networks for different programs. A program is either in the VPN with all networks or outside it.
