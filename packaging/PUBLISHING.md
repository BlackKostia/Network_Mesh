# Publishing

[Українською](PUBLISHING.uk.md)

## Setting up, once

1. **The signing key.** Run `packaging/repo/new-key.sh` on your own computer and follow what it prints: the key goes into the secret `SIGNING_KEY` of this repository, and a copy into a safe place.
2. **GitHub Pages.** [Settings → Pages](https://github.com/BlackKostia/Network_Mesh/settings/pages), “Source”: **GitHub Actions**.
3. **The site.** [Actions → Site](https://github.com/BlackKostia/Network_Mesh/actions/workflows/site.yml) → “Run workflow”. A minute later the package repositories are at https://blackkostia.github.io/Network_Mesh/. The pages themselves are at https://netmost.github.io/: [its own Site](https://github.com/netmost/netmost.github.io/actions/workflows/site.yml) publishes them within an hour after a release, or at once with “Run workflow”.

4. **Updates.** The workflow Release signs every version with the same `SIGNING_KEY`. Its public part stands in `trusted` in `internal/update/sign.go`, and installed copies take only what it has signed. `go run ./packaging/sign/release public network-mesh.asc` turns the public key of the repositories into that line. The Android app is signed with it too. So the secret must not be exchanged for another key: installed copies would refuse the next version, and the release stops before that.

The one-command install for Fedora and openSUSE works from the first release that has an `.rpm`.

## Every release

[Actions → Release](https://github.com/BlackKostia/Network_Mesh/actions/workflows/release.yml) → “Run workflow”, as before. The site and the apt and dnf repositories then update themselves.

### A key outside GitHub, if you want one

`SIGNING_KEY` is on GitHub, so it does not help if somebody takes over the account there. A key that stays on your own computer does, at the price of one command after each release:

1. `go build -o network-mesh-sign ./packaging/sign`, then `./network-mesh-sign key`. Keep a copy of the file on a USB stick. Without the file or its password installed copies can never be updated again.
2. Add the line that it prints to `trusted`, next to the old one, and publish a version.
3. After that remove the old line and the signing from `release.yml`, publish, and from then on run `./network-mesh-sign 0.15.0` after each release, with its number, and drop the `.sig` file where the tool says. Until then the program tells its users that the version is not signed yet.

## winget

winget is a catalogue of Microsoft. A new version gets there with a pull request to [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs), which their robots and moderators check.

1. Open the last run of [Site](https://github.com/BlackKostia/Network_Mesh/actions/workflows/site.yml), download `winget-<version>` under “Artifacts” and unpack it.
2. [Fork winget-pkgs](https://github.com/microsoft/winget-pkgs/fork).
3. In your fork: “Add file” → “Upload files”, drag the folder `manifests` there, choose “Create a new branch” and then “Propose changes”.
4. Open the pull request to `microsoft/winget-pkgs` and accept the license agreement when the bot asks for it.

It is better to sign the installer first. In our test on Windows, `winget install` waited for ever until Windows was told not to ask about unknown publishers of `.exe` files. The test (`packages.yml`) installs from a local manifest, so it is not known if the catalogue behaves the same.

After it is accepted, `winget install BlackKostia.NetworkMesh` works, and the command can go to the site and the README.

## Flatpak

There is none, on purpose. The network parts of the program need `pkexec`, systemd and a virtual adapter of the system, which the sandbox does not give. [Flathub](https://docs.flathub.org/docs/for-app-authors/requirements) does not accept programs that depend on the host in this way, nor manifests made with AI.

## Pictures and the video

They show `site/try/demo.js`, a computer with invented networks. After changes of the interface:

    site/build.sh /tmp/site
    node site/video/shots.js /tmp/site /tmp/shots
    node site/video/make.js /tmp/site /tmp/video en
    node site/video/make.js /tmp/site /tmp/video uk
    node site/video/manual.js /tmp/site /tmp/manual en
    node site/video/manual.js /tmp/site /tmp/manual uk

The pages use the pictures as WebP (quality 80) in `site/pages/img`: `pause` there is `router` of `shots.js`, the others keep their names. The posters are the picture at the 4th second of the video. The site takes its pages from `main` and the files from the latest release, so new features go to `main` just before their release.
