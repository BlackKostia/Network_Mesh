# Мови

[English](TRANSLATING.md)

Netmost є українською та англійською. Обома мовами є все: програма, її довідка, програма для Android, встановлювач, сайт із посібником і описи на GitHub. Тут написано, як це зберегти і як додати ще одну мову.

## Змінити текст

Змінюйте його всіма мовами в одному pull request. На сайті замість назви й адрес пишіть `APP_NAME`, `https://SITE/` і `https://REPO`: їх підставляє `site/build.sh`. Нову сторінку додайте й до `site/pages/llms.txt`. `go test -tags headless .` порівнює мови й називає, чого бракує: тексту, теми довідки, місця для назви на зразок `{0}`, розділу чи знімка на сайті, документа. Якщо якийсь текст усе ж пропущено, програма покаже його англійською.

## Додати мову

Приклади для польської, `pl`. Після кожного кроку перевірка скаже, що лишилося.

1. `internal/lang/lang.go`: додайте `"pl"` до `All`. Тоді на польській системі програма запуститься польською.
2. `ui/i18n.js`: додайте `pl: "Polski"` до `LANGUAGES`. Так мова з'явиться в «Налаштуваннях».
3. Тексти вікна: скопіюйте частину `en` з `ui/i18n.js` у новий файл `ui/i18n.pl.js` як `STRINGS.pl = {…};`, а частину `en` з `ui/help.js` у `ui/help.pl.js` як `MANUAL.pl = […];`. Перекладіть їх і підключіть обидва файли в `ui/index.html` після `help.js`.
4. `texts.go`: меню значка та сповіщення. `inviteText` у `internal/engine/invites.go`: сторінка, яку бачать гості.
5. `CHANGELOG.pl.md`: список змін або принаймні версії відтепер. `main.go` додає його в програму, а `release.yml` у текст випуску під заголовком `## Polski`.
6. Android: третій текст у кожному записі `android/app/src/main/assets/ui/text.js` і `'pl'` у `LANGS`, тека `res/values-pl`, рядок у `res/xml/languages.xml` і список змін у `build.gradle.kts`.
7. Тексти системи: `packaging/windows/installer.nsi`, `packaging/deb/network-mesh.policy`, `packaging/deb/network-mesh.desktop`, `packaging/deb/netmost-restore-internet.desktop`, `packaging/deb/restore-internet`, `rescue/main_windows.go`, `packaging/winget/build.sh`, `build/darwin/Info.plist`, `internal/elevate/elevate_darwin.go`.
8. Сайт: сторінки з `site/pages` у теці `site/pages/pl`, посилання між мовами вгорі кожної сторінки та знімки, зроблені за допомогою `node site/video/manual.js <сайт> <тека> pl` і `shots.js`.
9. Документи: `README.pl.md` та інші.

Мова, у якій слова змінюються з числами або яку пишуть справа наліво, спершу потребує змін в інтерфейсі.

## Як писати

- Для звичайних людей: короткі речення й приклади з життя. Технічні подробиці йдуть у частини для досвідчених.
- Кнопки та сторінки в посібнику й довідці називаються точно так, як у програмі.
- Назви програм, протоколів і команд не перекладаються.
