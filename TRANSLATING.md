# Languages

[Українською](TRANSLATING.uk.md)

Netmost is in English and Ukrainian. Everything exists in both: the program, its help, the Android app, the installer, the site with the manual, and the descriptions on GitHub. This tells how to keep it so, and how to add one more language.

## Changing a text

Change it in every language in the same pull request. On the site, write `APP_NAME`, `https://SITE/` and `https://REPO` instead of the name and the addresses: `site/build.sh` fills them in. A new page also goes into `site/pages/llms.txt`. `go test -tags headless .` compares the languages and names what is missing: a text, a topic of the help, a place for a name such as `{0}`, a section or a picture of the site, a document. A text that slipped through is shown in English.

## Adding a language

The examples are for Polish, `pl`. After each step the test above tells what is left.

1. `internal/lang/lang.go`: add `"pl"` to `All`. The program then starts in Polish on a Polish system.
2. `ui/i18n.js`: add `pl: "Polski"` to `LANGUAGES`. That puts it into “Settings”.
3. The texts of the window: copy the part `en` of `ui/i18n.js` into a new file `ui/i18n.pl.js` as `STRINGS.pl = {…};`, and the part `en` of `ui/help.js` into `ui/help.pl.js` as `MANUAL.pl = […];`. Translate them, and load both files in `ui/index.html` after `help.js`.
4. `texts.go`: the menu of the icon and the notifications. `inviteText` in `internal/engine/invites.go`: the page that guests see.
5. `CHANGELOG.pl.md`: the list of changes, or at least the versions from now on. `main.go` puts it into the program, `release.yml` into the text of a release under the heading `## Polski`.
6. Android: a third text in every entry of `android/app/src/main/assets/ui/text.js` and `'pl'` in `LANGS`, the folder `res/values-pl`, a line in `res/xml/languages.xml`, and the list of changes in `build.gradle.kts`.
7. Texts of the system: `packaging/windows/installer.nsi`, `packaging/deb/network-mesh.policy`, `packaging/deb/network-mesh.desktop`, `packaging/deb/netmost-restore-internet.desktop`, `packaging/deb/restore-internet`, `rescue/main_windows.go`, `packaging/winget/build.sh`, `build/darwin/Info.plist`, `internal/elevate/elevate_darwin.go`.
8. The site: the pages of `site/pages` in a folder `site/pages/pl`, links between the languages at the top of every page, and pictures made with `node site/video/manual.js <site> <folder> pl` and `shots.js`.
9. Documents: `README.pl.md` and the others.

A language whose words change with numbers, or that is written from right to left, needs some work in the interface first.

## How to write

- For ordinary people: short sentences and everyday examples. Technical details go into the parts for the experienced.
- Buttons and pages are called in the manual and the help exactly as in the program.
- Names of programs, protocols and commands are not translated.
