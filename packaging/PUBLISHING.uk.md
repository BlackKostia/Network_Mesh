# Публікація

[English](PUBLISHING.md)

## Підготовка, один раз

1. **Ключ для підпису.** Запустіть `packaging/repo/new-key.sh` на власному комп'ютері та виконайте те, що він напише: ключ іде в секрет `SIGNING_KEY` цього репозиторію, а копія в надійне місце.
2. **GitHub Pages.** [Settings → Pages](https://github.com/BlackKostia/Network_Mesh/settings/pages), «Source»: **GitHub Actions**.
3. **Сайт.** [Actions → Site](https://github.com/BlackKostia/Network_Mesh/actions/workflows/site.yml) → «Run workflow». За хвилину сховища пакетів будуть на https://blackkostia.github.io/Network_Mesh/. Самі сторінки живуть на https://netmost.github.io/: їх публікує [окремий Site](https://github.com/netmost/netmost.github.io/actions/workflows/site.yml) протягом години після випуску або одразу, якщо натиснути «Run workflow».

4. **Оновлення.** Сценарій Release підписує кожну версію тим самим `SIGNING_KEY`. Його відкрита частина стоїть у `trusted` у файлі `internal/update/sign.go`, і встановлені програми приймають лише те, що ним підписано. `go run ./packaging/sign/release public network-mesh.asc` перетворює відкритий ключ репозиторіїв на такий рядок. Програма для Android підписується ним само. Тому секрет не можна замінити іншим ключем: встановлені програми відмовляться від наступної версії, а випуск зупиниться ще до того.

Встановлення однією командою у Fedora та openSUSE працює з першого випуску, у якому є `.rpm`.

## Кожен випуск

[Actions → Release](https://github.com/BlackKostia/Network_Mesh/actions/workflows/release.yml) → «Run workflow», як і раніше. Сайт і репозиторії apt та dnf потім оновлюються самі.

### Ключ поза GitHub, якщо захочете

`SIGNING_KEY` лежить на GitHub, тому не допоможе, якщо хтось захопить там обліковий запис. Ключ, який лишається на вашому комп'ютері, допоможе, але за це доведеться виконувати одну команду після кожного випуску:

1. `go build -o network-mesh-sign ./packaging/sign`, потім `./network-mesh-sign key`. Збережіть копію файлу на флешці. Без файлу або його пароля встановлені програми вже ніколи не вдасться оновити.
2. Додайте рядок, який він надрукує, до `trusted` поруч зі старим і опублікуйте версію.
3. Після цього приберіть старий рядок і підписування з `release.yml`, опублікуйте, і відтоді після кожного випуску виконуйте `./network-mesh-sign 0.15.0` з його номером та перетягуйте файл `.sig` туди, куди скаже програма. До того часу програма казатиме користувачам, що версію ще не підписано.

## winget

winget є каталогом Microsoft. Нова версія потрапляє туди через pull request до [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs), який перевіряють їхні роботи та модератори.

1. Відкрийте останній запуск [Site](https://github.com/BlackKostia/Network_Mesh/actions/workflows/site.yml), завантажте `winget-<версія>` у розділі «Artifacts» і розпакуйте.
2. [Зробіть копію (fork) winget-pkgs](https://github.com/microsoft/winget-pkgs/fork).
3. У своїй копії: «Add file» → «Upload files», перетягніть туди теку `manifests`, виберіть «Create a new branch», а потім «Propose changes».
4. Відкрийте pull request до `microsoft/winget-pkgs` і прийміть ліцензійну угоду, коли бот про неї запитає.

Краще спершу підписати встановлювач. Під час нашої перевірки у Windows `winget install` чекав без кінця, доки Windows не сказали не питати про невідомих видавців файлів `.exe`. Перевірка (`packages.yml`) встановлює з локального маніфесту, тому невідомо, чи каталог поводиться так само.

Коли заявку приймуть, запрацює `winget install BlackKostia.NetworkMesh`, і цю команду можна буде додати на сайт і в README.

## Flatpak

Його немає навмисно. Мережевим частинам програми потрібні `pkexec`, systemd і віртуальний адаптер системи, а пісочниця їх не дає. [Flathub](https://docs.flathub.org/docs/for-app-authors/requirements) не приймає ні програм, які так залежать від системи, ні маніфестів, зроблених за допомогою ШІ.

## Знімки й відео

Вони показують `site/try/demo.js`, комп'ютер з вигаданими мережами. Після змін інтерфейсу:

    site/build.sh /tmp/site
    node site/video/shots.js /tmp/site /tmp/shots
    node site/video/make.js /tmp/site /tmp/video en
    node site/video/make.js /tmp/site /tmp/video uk
    node site/video/manual.js /tmp/site /tmp/manual en
    node site/video/manual.js /tmp/site /tmp/manual uk

Сторінки беруть знімки у форматі WebP (якість 80) з `site/pages/img`: `pause` там це `router` із `shots.js`, решта мають ті самі назви. Заставки відео є кадром на 4-й секунді. Сайт бере сторінки з `main`, а файли з останнього випуску, тому нові функції потрапляють у `main` безпосередньо перед своїм випуском.
