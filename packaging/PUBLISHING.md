# Publishing

## Setting up, once

1. **The signing key.** Run `packaging/repo/new-key.sh` on your own computer and follow what it prints: the key goes into the secret `SIGNING_KEY` of this repository, and a copy into a safe place.
2. **GitHub Pages.** [Settings → Pages](https://github.com/BlackKostia/Network_Mesh/settings/pages), “Source”: **GitHub Actions**.
3. **The site.** [Actions → Site](https://github.com/BlackKostia/Network_Mesh/actions/workflows/site.yml) → “Run workflow”. A minute later it is at https://blackkostia.github.io/Network_Mesh/

The one-command install for Fedora and openSUSE works from the first release that has an `.rpm`.

## Every release

[Actions → Release](https://github.com/BlackKostia/Network_Mesh/actions/workflows/release.yml) → “Run workflow”, as before. The site and the apt and dnf repositories then update themselves.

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
