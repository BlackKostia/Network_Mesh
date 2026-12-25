"use strict";
/* The manual: groups of topics, [id, title, summary, parts]. A part is a
   paragraph, or steps in a list, or an object: list (without order), names (a
   table of examples), tip, warn, code, flow (a picture of stations in a row)
   or go (a page to open). **Bold** marks names of controls. */

const MANUAL = {
  uk: [
    ["Початок", [
      ["start", "Почати за три кроки", "Додати мережу, увійти й відкрити пристрої програмам", [
        "Network_Mesh тримає одночасно кілька мереж Tailscale. Їхні пристрої відкриваються у звичайних програмах цього комп'ютера, а за потреби мережі з'єднуються між собою мостами.",
        { flow: ["Ваші програми", "Network_Mesh", "Мережі Tailscale", "Пристрої"] },
        ["Натисніть **Додати мережу** і дайте їй назву, наприклад «Робота».", "Натисніть **Увійти в браузері** та увійдіть в обліковий запис цієї мережі.", "На сторінці **Програми й сайти** ввімкніть **Для всіх програм**. Система один раз запитає пароль адміністратора."],
        "Готово. Тепер пристрій відкривається за своїм іменем у будь-якій програмі. Для наступної мережі повторіть перші два кроки.",
        { tip: "Якщо браузер сам входить не в той обліковий запис, натисніть **Копіювати посилання** й відкрийте його в приватному вікні." },
        { go: "networks" },
      ]],
      ["parts", "Що де знаходиться", "Коротко про кожну сторінку", [
        { names: [["Огляд", "Чи все працює і що потребує уваги. Головні перемикачі та режими."], ["Мережі", "Ваші мережі Tailscale і Headscale: вхід, параметри, журнал."], ["Пристрої", "Усі пристрої з усіх мереж в одному списку: пошук, перевірка, SSH, віддалений стіл."], ["Інші VPN", "WireGuard, OpenVPN і ZeroTier, які є в системі."], ["Програми й сайти", "Як програми цього комп'ютера потрапляють у мережі."], ["Мости", "Як пристрої однієї мережі потрапляють в іншу."], ["Статистика", "Швидкість і обсяг трафіку мереж, VPN, мостів і пристроїв."], ["Діагностика", "Де саме обрив, якщо щось не відкривається."]], plain: true },
        "Колір крапки всюди означає одне й те саме: зелена працює, жовта чекає, червона має помилку, порожнє кільце вимкнено.",
        "Знак питання біля заголовка відкриває довідку саме про цю сторінку.",
      ]],
    ]],
    ["Доступ із цього комп'ютера", [
      ["access", "Відкрити пристрій у будь-якій програмі", "Режим «Для всіх програм»: SSH, бази даних, файли", [
        ["Відкрийте **Програми й сайти** і ввімкніть **Для всіх програм**.", "Підтвердьте пароль адміністратора. Це потрібно один раз.", "Звертайтеся до пристрою за іменем у будь-якій програмі."],
        { names: [["nas.tail1234.ts.net", "Повне ім'я, як у консолі Tailscale. Найнадійніше."], ["nas", "Коротке ім'я. Якщо таке є в кількох мережах, відкриється перша зі списку мереж."], ["nas.robota.tsm", "Пристрій саме з мережі з коротким іменем robota."], ["192.168.1.10.robota.tsm", "Адреса за маршрутизатором цієї мережі."]] },
        { code: "ssh user@nas.tail1234.ts.net" },
        "Як це влаштовано. Усі мережі Tailscale видають адреси з одного діапазону 100.64.0.0/10, тому вони можуть збігатися. Програма дає кожному пристрою ще одну адресу, яка є лише на цьому комп'ютері й не повторюється. Система питає програму тільки про імена ваших мереж і надсилає їй тільки з'єднання на ці адреси.",
        { list: ["Решта інтернету йде як раніше.", "Маршрути WireGuard, OpenVPN, ZeroTier і офіційного Tailscale не змінюються.", "Працюють TCP, UDP і ping.", "Коли програму закрито, система повертається до звичайної роботи сама."] },
        { warn: "Якщо короткому імені відповідає і пристрій у вашій домашній мережі, користуйтеся повним іменем." },
        { go: "access" },
      ]],
      ["devices", "Знайти пристрій і під'єднатися", "Пошук, SSH і віддалений стіл одним натисканням", [
        ["Відкрийте **Пристрої** й почніть вводити ім'я, адресу або власника.", "**Перевірити** показує, чи відповідає пристрій і чи з'єднання пряме.", "**Під'єднатися** відкриває SSH або віддалений стіл Windows. Програма запам'ятає користувача."],
        "Відкриється звичайна програма комп'ютера, і пароль запитає вона. Для віддаленого стола в Linux потрібен freerdp або Remmina.",
        { tip: "На самому пристрої SSH або віддалений стіл мають бути ввімкнені." },
        { go: "devices" },
      ]],
      ["sites", "Відкрити сайт через потрібну мережу", "Для сайтів, які пускають лише з певної мережі", [
        "Пристрої ваших мереж відкриваються в браузері самі, додавати їх не треба. Список потрібен для сайтів поза мережами, які мають відкриватися через одну з них.",
        ["На сторінці **Програми й сайти** натисніть **Додати сайт**.", "Вставте адресу. Можна вставити посилання цілком.", "Виберіть мережу та збережіть."],
        "Після цього просто вводьте адресу у своєму браузері.",
        { warn: "Для звичайного сайту в інтернеті мережі потрібен вихідний вузол. Це пристрій, якому дозволили бути виходом в інтернет. Виберіть його в параметрах мережі." },
        { tip: "Щоб сайт ішов через мережу не лише в браузері, увімкніть у його вікні **Відкривати так у всіх програмах**. Перемикач з'являється, коли працює режим «Для всіх програм»." },
        "Firefox має використовувати налаштування проксі системи: Налаштування, Загальні, Параметри мережі.",
        { go: "access" },
      ]],
      ["ports", "Відкрити порт на 127.0.0.1", "Для програм, які приймають лише локальну адресу", [
        "Порт далекого пристрою стає портом цього комп'ютера. З режимом «Для всіх програм» це потрібно рідко.",
        ["На сторінці **Програми й сайти** натисніть **Відкрити порт** або натисніть **Порт** біля пристрою.", "Вкажіть порт пристрою і порт на цьому комп'ютері."],
        { names: [["127.0.0.1:15432", "Так програма звертається до бази даних на порту 5432 пристрою db."]] },
        { warn: "Адреса 0.0.0.0 у додаткових параметрах відкриває порт усім у вашій локальній мережі." },
        { go: "access" },
      ]],
      ["routes", "Мережі за маршрутизатором", "Адреси 192.168.x.x, які відкриває пристрій мережі", [
        "Деякі пристрої відкривають цілі мережі за собою, наприклад офісну 192.168.1.0/24. На сторінці **Пристрої** під іменем видно, які саме.",
        { list: ["З режимом «Для всіх програм» адреса відкривається відразу, якщо додати коротке ім'я мережі: 192.168.1.10.robota.tsm.", "Щоб звертатися просто до 192.168.1.10, відкрийте мережу на сторінці **Програми й сайти**, у розділі **Мережі за пристроями**."] },
        "Програма не відкриває мережу, до якої комп'ютер уже підключений іншим шляхом. Інакше перестало б працювати те, що працює зараз. Перший спосіб діє і тоді, навіть коли в двох мережах однакові адреси.",
        { go: "access" },
      ]],
    ]],
    ["З'єднання мереж", [
      ["bridges", "Дати одній мережі доступ до іншої", "Мости: порт, пристрій або ціла підмережа", [
        "Міст потрібен, коли пристрій з однієї мережі має користуватися чимось в іншій. Він іде через цей комп'ютер і працює, поки програма запущена.",
        { flow: ["Колега в мережі «Робота»", "Цей комп'ютер", "NAS у мережі «Дім»"] },
        { names: [["Один порт", "Наприклад, вебсторінка домашнього NAS для колег. Найпростіше й найбезпечніше."], ["Увесь пристрій", "Усі порти одного пристрою."], ["Підмережу", "Усі адреси за маршрутизатором. Маршрут треба схвалити в консолі першої мережі."]], plain: true },
        ["Натисніть **Створити міст** і виберіть, що з'єднати.", "**Доступ отримує мережа**: звідки заходитимуть.", "**Відкривається мережа**: куди потраплятимуть.", "Вкажіть пристрій і порт та збережіть.", "Скопіюйте адресу під мостом і передайте тому, хто нею користуватиметься."],
        "В обох списках є й мережі самого комп'ютера: Wi-Fi, Ethernet, WireGuard, OpenVPN, ZeroTier, Docker.",
        { tip: "Вкладка **Карта** показує всі мости разом. Натисніть на міст, щоб перевірити його." },
        { go: "bridges" },
      ]],
      ["limits", "Обмежити міст", "Хто, як довго і що видно в журналі", [
        { list: ["**Хто може користуватися**: усі або лише вибрані пристрої та адреси. Решті міст відмовить.", "**Час роботи**: 1, 2, 8 або 24 години. Потім міст вимкнеться сам.", "**Журнал** показує, хто, коли й куди під'єднувався, скільки передав і кому відмовлено."] },
        { warn: "У другій мережі всі з'єднання моста виглядають як з'єднання цього комп'ютера." },
        { go: "bridges" },
      ]],
      ["vpn", "WireGuard, OpenVPN і ZeroTier", "Вмикати, налаштовувати й додавати", [
        "Сторінка **Інші VPN** показує підключення, які вже є в системі.",
        ["Натисніть на назву підключення.", "Перемикач вмикає і вимикає його, **Змінити** відкриває всі параметри.", "Після змін увімкнене підключення перезапуститься. Перевірте його й натисніть **Залишити нові**."],
        { tip: "Якщо за хвилину не підтвердити зміни, попередні налаштування повернуться самі. Тож помилка не відріже вас від мережі." },
        { list: ["«Увімкнено іншою програмою» означає, що VPN запущено, наприклад, у терміналі, і вимкнути його можна лише там.", "**Додати з файлу** приймає файли .ovpn і .conf. Для OpenVPN у Linux потрібен пакет network-manager-openvpn.", "ZeroTier вмикається цілком. Мережами в ньому керує адміністратор, тому потрібен пароль."] },
        "Щоб з'єднати таку мережу з Tailscale, увімкніть її та створіть міст.",
        { go: "vpn" },
      ]],
    ]],
    ["Щодня", [
      ["stats", "Скільки трафіку і яка швидкість", "Статистика мереж, VPN, мостів і пристроїв", [
        ["Відкрийте **Статистику** і виберіть період: 5 хвилин, година, доба або 30 днів.", "Натисніть у списку мережу, VPN або міст.", "Наведіть вказівник на графік, щоб побачити числа за певний час. **Показати числа** відкриває їх таблицею."],
        { names: [["Мережі", "Швидкість, обсяг, а нижче частка кожного пристрою, його затримка і шлях: напряму чи через ретранслятор."], ["Інші VPN", "Швидкість і обсяг. Затримку та шлях ці програми не повідомляють."], ["Мости й порти", "Скільки передано в кожен бік."], ["Мережі комп'ютера", "Увесь трафік Wi-Fi, Ethernet або Docker. VPN і Tailscale йдуть усередині нього, тому ці числа не додаються."]], plain: true },
        "Напряму швидше. Через ретранслятор з'єднання йде тоді, коли два пристрої не можуть побачити один одного, наприклад через суворий брандмауер.",
        { list: ["Сірі ділянки графіка означають, що програма не працювала. Щоб дані збиралися завжди, увімкніть **Працювати як служба** в **Налаштуваннях**.", "Трафік Tailscale рахується разом зі службовими пакетами, тому він трохи більший за розмір файлів.", "Програма рахує лише обсяг. Адреси сайтів і вміст вона не записує.", "Дані зберігаються тільки на цьому комп'ютері, **Очистити** видаляє їх."] },
        { go: "stats" },
      ]],
      ["modes", "Режими: усе одним натисканням", "Наприклад, «Робота» і «Дім»", [
        "Режим вмикає вибрані мережі, мости, сайти й порти, а решту вимикає.",
        ["Увімкніть усе, що потрібно.", "На сторінці **Огляд** у розділі **Режими** натисніть **Додати**. Усе ввімкнене вже позначене.", "Дайте назву і збережіть."],
        "Режими є також у меню значка в треї.",
        { go: "home" },
      ]],
      ["networks", "Параметри мережі", "Коротке ім'я, Headscale, вихідний вузол", [
        "Параметри відкриває кнопка **Змінити** на картці мережі.",
        { list: ["**Коротке ім'я** стає частиною адрес: nas.robota.tsm.", "**Сервер керування** потрібен для Headscale. Порожнє поле означає Tailscale.", "**Вихідний вузол** відкриває сайти поза мережею. На інший трафік комп'ютера він не впливає.", "**Користуватися підмережами** дає доступ до адрес за маршрутизаторами."] },
        { tip: "Щоб не входити знову кожні кілька місяців, вимкніть термін дії ключа для цього пристрою в консолі Tailscale." },
        { go: "networks" },
      ]],
      ["auto", "Трей, автозапуск і служба", "Щоб мережі працювали завжди", [
        { list: ["**Згортати в трей**: після закриття вікна мережі й мости працюють далі.", "**Запускати під час входу**: програма стартує сама, згорнутою.", "**Працювати як служба**: мережі підключаються разом із системою, навіть якщо ніхто не увійшов.", "**Сповіщення**: програма скаже, коли щось перестало працювати."] },
        { tip: "Для комп'ютера, який постійно тримає мости, виберіть службу." },
        "У GNOME значок у треї з'являється лише з розширенням AppIndicator.",
        { go: "settings" },
      ]],
      ["backup", "Перенести на інший комп'ютер", "Резервна копія налаштувань", [
        ["У **Налаштуваннях** натисніть **Зберегти копію**.", "На іншому комп'ютері натисніть **Відновити з копії**.", "Увійдіть у кожну мережу."],
        "Входів у копії немає навмисно: два комп'ютери не можуть бути одним пристроєм.",
        { warn: "У файлі є адреси й назви ваших мереж, тому не викладайте його у відкритий доступ." },
        { go: "settings" },
      ]],
      ["update", "Оновлення", "Нова версія однією кнопкою", [
        "Коли виходить нова версія, угорі з'являється смуга з кнопкою **Встановити**. Програма завантажить файл із GitHub, перевірить його, попросить пароль адміністратора й відкриється оновленою. Мережі та налаштування лишаються.",
        { go: "settings" },
      ]],
    ]],
    ["Якщо щось не так", [
      ["check", "Пристрій або сайт не відкривається", "Знайти, де саме обрив", [
        ["Відкрийте **Діагностику** й натисніть **Перевірити все**.", "Подивіться на перший червоний рядок. Він каже, де обрив і що зробити.", "Окрему адресу перевіряє кнопка **Перевірити адресу**."],
        { names: [["Порт закритий", "Пристрій працює, але потрібну програму на ньому не запущено."], ["Порт не відповідає", "Заважає брандмауер пристрою або правила доступу мережі."], ["У мережі немає такого пристрою", "Помилка в назві, інша мережа або не схвалено маршрут підмережі."], ["Потрібен вхід", "Закінчився ключ. Увійдіть знову на сторінці **Мережі**."]], plain: true },
        { go: "check" },
      ]],
      ["names", "Імена пристроїв не працюють", "Для режиму «Для всіх програм»", [
        ["Перевірте, чи ввімкнено **Для всіх програм** на сторінці **Програми й сайти**.", "Якщо там червоне повідомлення, натисніть **Налаштувати знову**.", "Спробуйте повне ім'я замість короткого."],
        { list: ["У Linux імена працюють через службу systemd-resolved. Вона є в Ubuntu, Linux Mint і Fedora. Без неї діють лише адреси зі сторінки **Пристрої**.", "Якщо ви підключені до тієї самої мережі офіційним Tailscale, повні імена відкриває він.", "Браузер зі своїм «захищеним DNS» може не питати систему. Тоді вимкніть його або ввімкніть **У браузерах**."] },
        { go: "access" },
      ]],
      ["safe", "Безпека", "Хто що бачить і кому відкрито", [
        { list: ["Режим «Для всіх програм» відкриває мережі лише програмам цього комп'ютера.", "Міст відкриває доступ усім, кого пускають правила першої мережі. Якщо треба вужче, обмежте його.", "Пароль адміністратора питає система. Програма його не бачить і сама з правами адміністратора не працює.", "Паролі SSH і віддаленого стола програма теж не бачить, а ключі авторизації на диск не записує."] },
      ]],
    ]],
  ],
  en: [
    ["Getting started", [
      ["start", "Start in three steps", "Add a network, sign in, open devices to programs", [
        "Network_Mesh keeps several Tailscale networks connected at once. Their devices open in the ordinary programs of this computer, and bridges can link the networks with each other.",
        { flow: ["Your programs", "Network_Mesh", "Tailscale networks", "Devices"] },
        ["Press **Add network** and give it a name, for example “Work”.", "Press **Sign in with browser** and sign in to that network's account.", "Turn on **For all programs** on the **Apps and sites** page. The system asks for the administrator's password once."],
        "That is all. A device now opens by its name in any program. Repeat the first two steps for the next network.",
        { tip: "If the browser picks the wrong account by itself, press **Copy link** and open it in a private window." },
        { go: "networks" },
      ]],
      ["parts", "What is where", "Each page in a sentence", [
        { names: [["Overview", "Whether everything works and what needs attention. The main switches and the modes."], ["Networks", "Your Tailscale and Headscale networks: sign-in, options, log."], ["Devices", "All devices of all networks in one list: search, test, SSH, remote desktop."], ["Other VPNs", "WireGuard, OpenVPN and ZeroTier connections of the system."], ["Apps and sites", "How programs of this computer reach the networks."], ["Bridges", "How devices of one network reach another."], ["Statistics", "Speed and traffic of networks, VPNs, bridges and devices."], ["Diagnostics", "Where the way breaks if something does not open."]], plain: true },
        "The color of a dot means the same everywhere: green works, yellow waits, red has an error, an empty ring is off.",
        "The question mark next to a heading opens the help about that page.",
      ]],
    ]],
    ["From this computer", [
      ["access", "Open a device in any program", "“For all programs”: SSH, databases, files", [
        ["Open **Apps and sites** and turn on **For all programs**.", "Confirm with the administrator's password. This happens once.", "Use the device's name in any program."],
        { names: [["nas.tail1234.ts.net", "The full name, as in the Tailscale console. The most reliable."], ["nas", "The short name. If several networks have it, the first one in the list of networks opens."], ["nas.work.tsm", "The device in the network with the short name work."], ["192.168.1.10.work.tsm", "An address behind a router of that network."]] },
        { code: "ssh user@nas.tail1234.ts.net" },
        "How it works. All Tailscale networks hand out addresses from the same range, 100.64.0.0/10, so two devices can have the same one. The program gives every device one more address, which exists only on this computer and never repeats. The system asks the program only about names in your networks and sends it only connections to those addresses.",
        { list: ["The rest of the internet goes the way it did before.", "The routes of WireGuard, OpenVPN, ZeroTier and the official Tailscale don't change.", "TCP, UDP and ping work.", "When the program is closed, the system goes back to normal by itself."] },
        { warn: "If a device in your home network has the same short name, use the full name." },
        { go: "access" },
      ]],
      ["devices", "Find a device and connect", "Search, SSH and remote desktop in one click", [
        ["Open **Devices** and start typing a name, an address or an owner.", "**Test** shows whether the device answers and whether the connection is direct.", "**Connect** opens SSH or Windows remote desktop. The program remembers the user."],
        "An ordinary program of the computer opens and asks for the password. Remote desktop on Linux needs freerdp or Remmina.",
        { tip: "SSH or remote desktop must be turned on on the device itself." },
        { go: "devices" },
      ]],
      ["sites", "Open a site through a chosen network", "For sites that only let one network in", [
        "Devices of your networks open in the browser by themselves and need no entry. The list is for sites outside the networks that should open through one of them.",
        ["Press **Add site** on the **Apps and sites** page.", "Paste the address. A whole link works too.", "Choose the network and save."],
        "Then just type the address in your browser.",
        { warn: "For an ordinary site on the internet, the network needs an exit node: a device that is allowed to be the way out to the internet. Choose it in the network's options." },
        { tip: "To send a site through the network in more than the browser, turn on **Open it this way in all programs** in its window. The switch is there while “For all programs” is on." },
        "Firefox has to use the system's proxy settings: Settings, General, Network Settings.",
        { go: "access" },
      ]],
      ["ports", "Open a port at 127.0.0.1", "For programs that accept only a local address", [
        "A port of a distant device becomes a port of this computer. With “For all programs” you rarely need this.",
        ["Press **Open port** on the **Apps and sites** page, or **Port** next to a device.", "Enter the port of the device and the port on this computer."],
        { names: [["127.0.0.1:15432", "This is how a program reaches the database on port 5432 of the device db."]] },
        { warn: "The address 0.0.0.0 in the additional options opens the port to everyone on your local network." },
        { go: "access" },
      ]],
      ["routes", "Networks behind a router", "192.168.x.x addresses that a device opens", [
        "Some devices open whole networks behind them, for example the office's 192.168.1.0/24. The **Devices** page shows them under the name.",
        { list: ["With “For all programs”, an address opens right away if you add the network's short name: 192.168.1.10.work.tsm.", "To use just 192.168.1.10, open the network on the **Apps and sites** page, under **Networks behind devices**."] },
        "The program does not open a network that the computer already reaches another way, because what works now would stop working. The first way works even then, and also when two networks have the same addresses.",
        { go: "access" },
      ]],
    ]],
    ["Linking networks", [
      ["bridges", "Give one network access to another", "Bridges: a port, a device or a whole subnet", [
        "You need a bridge when a device in one network has to use something in another. It goes through this computer and works while the program runs.",
        { flow: ["A colleague in “Work”", "This computer", "The NAS in “Home”"] },
        { names: [["One port", "For example, the web page of your home NAS for colleagues. The simplest and safest."], ["Whole device", "All ports of one device."], ["Subnet", "All addresses behind a router. The route has to be approved in the console of the first network."]], plain: true },
        ["Press **Create bridge** and choose what to connect.", "**Network that gets access**: where people come from.", "**Network being opened**: where they get to.", "Enter the device and port, and save.", "Copy the address under the bridge and give it to whoever will use it."],
        "Both lists also hold networks of the computer itself: Wi-Fi, Ethernet, WireGuard, OpenVPN, ZeroTier, Docker.",
        { tip: "The **Map** tab shows all bridges together. Click a bridge to test it." },
        { go: "bridges" },
      ]],
      ["limits", "Limit a bridge", "Who, for how long, and what the log shows", [
        { list: ["**Who may use it**: everyone, or only chosen devices and addresses. The bridge refuses the rest.", "**Working time**: 1, 2, 8 or 24 hours. Then the bridge turns itself off.", "**Log** shows who connected, when and where to, how much was transferred and who was refused."] },
        { warn: "In the second network, all connections of a bridge look like this computer's." },
        { go: "bridges" },
      ]],
      ["vpn", "WireGuard, OpenVPN and ZeroTier", "Turn on, change and add", [
        "The **Other VPNs** page shows connections that the system already has.",
        ["Click the name of a connection.", "The switch turns it on and off, **Edit** opens all its options.", "After a change, a connection that is on starts again. Check it and press **Keep the new ones**."],
        { tip: "If you don't confirm a change within a minute, the old settings return by themselves. So a mistake does not cut you off." },
        { list: ["“Turned on by another program” means that the VPN was started, for example, in a terminal and can only be turned off there.", "**Add from a file** takes .ovpn and .conf files. OpenVPN on Linux needs the package network-manager-openvpn.", "ZeroTier is turned on as a whole. The administrator manages its networks, so it needs the password."] },
        "To link such a network with Tailscale, turn it on and create a bridge.",
        { go: "vpn" },
      ]],
    ]],
    ["Every day", [
      ["stats", "How much traffic, how fast", "Statistics of networks, VPNs, bridges and devices", [
        ["Open **Statistics** and choose a period: 5 minutes, an hour, a day or 30 days.", "Click a network, a VPN or a bridge in the list.", "Point at the chart to see the numbers of a moment. **Show numbers** opens them as a table."],
        { names: [["Networks", "Speed, amount, and below them each device with its share, its delay and the way to it: direct or through a relay."], ["Other VPNs", "Speed and amount. These programs do not tell the delay or the way."], ["Bridges and ports", "How much went each way."], ["Networks of this computer", "All traffic of Wi-Fi, Ethernet or Docker. VPNs and Tailscale travel inside it, so these numbers do not add up."]], plain: true },
        "Direct is faster. A connection goes through a relay when two devices can't see each other, for example because of a strict firewall.",
        { list: ["Grey parts of the chart mean that the program was not running. To collect data all the time, turn on **Run as a service** in **Settings**.", "Tailscale traffic includes service packets, so it is a little more than the size of the files.", "The program counts amounts only. It does not record addresses of sites or any content.", "Data stays on this computer, and **Clear** deletes it."] },
        { go: "stats" },
      ]],
      ["modes", "Modes: everything in one click", "For example, “Work” and “Home”", [
        "A mode turns on the chosen networks, bridges, sites and ports, and turns off the rest.",
        ["Turn on everything you need.", "Press **Add** under **Modes** on the **Overview** page. What is on is already ticked.", "Give it a name and save."],
        "The tray icon's menu has the modes too.",
        { go: "home" },
      ]],
      ["networks", "Options of a network", "Short name, Headscale, exit node", [
        "**Edit** on the card of a network opens its options.",
        { list: ["**Short name** becomes part of addresses: nas.work.tsm.", "**Control server** is for Headscale. An empty field means Tailscale.", "**Exit node** opens sites outside the network. It does not affect other traffic of the computer.", "**Use subnets** gives access to addresses behind routers."] },
        { tip: "To avoid signing in again every few months, turn off key expiry for this device in the Tailscale console." },
        { go: "networks" },
      ]],
      ["auto", "Tray, automatic start and service", "So that networks always work", [
        { list: ["**Hide in the tray**: networks and bridges keep working after you close the window.", "**Start at login**: the program starts by itself, hidden.", "**Run as a service**: networks connect together with the system, even if nobody has logged in.", "**Notifications**: the program tells you when something stops working."] },
        { tip: "Choose the service for a computer that keeps bridges up all the time." },
        "GNOME shows the tray icon only with the AppIndicator extension.",
        { go: "settings" },
      ]],
      ["backup", "Move to another computer", "A backup of the settings", [
        ["Press **Save a backup** in **Settings**.", "Press **Restore a backup** on the other computer.", "Sign in to every network."],
        "The backup holds no sign-ins on purpose: two computers can't be one device.",
        { warn: "The file contains addresses and names of your networks, so don't make it public." },
        { go: "settings" },
      ]],
      ["update", "Updates", "A new version with one button", [
        "When there is a new version, a bar with **Install** appears at the top. The program downloads the file from GitHub, checks it, asks for the administrator's password and opens again updated. Networks and settings stay.",
        { go: "settings" },
      ]],
    ]],
    ["If something is wrong", [
      ["check", "A device or site does not open", "Find where the way breaks", [
        ["Open **Diagnostics** and press **Check everything**.", "Look at the first red line. It says where the way breaks and what to do.", "**Check an address** tests a single address."],
        { names: [["The port is closed", "The device works, but the program you need is not running on it."], ["The port does not answer", "The device's firewall or the network's access rules block it."], ["No such device in the network", "A typo, a different network, or a subnet route that is not approved."], ["Sign-in needed", "The key has expired. Sign in again on the **Networks** page."]], plain: true },
        { go: "check" },
      ]],
      ["names", "Device names don't work", "About “For all programs”", [
        ["Check that **For all programs** is on on the **Apps and sites** page.", "If there is a red message, press **Set up again**.", "Try the full name instead of the short one."],
        { list: ["On Linux, names work through the service systemd-resolved. Ubuntu, Linux Mint and Fedora have it. Without it only the addresses on the **Devices** page work.", "If the official Tailscale is connected to the same network, it opens the full names.", "A browser with its own “secure DNS” may not ask the system. Turn that off, or turn on **In browsers**."] },
        { go: "access" },
      ]],
      ["safe", "Safety", "Who sees what and who gets in", [
        { list: ["“For all programs” opens the networks only to programs of this computer.", "A bridge is open to everyone whom the first network's rules let through. Limit it if that is too many.", "The system asks for the administrator's password. The program never sees it and does not run as administrator itself.", "It never sees SSH and remote desktop passwords either, and does not write auth keys to disk."] },
      ]],
    ]],
  ],
};

let helpQuery = "", helpTopic = "";
const rich = (s) => s.split("**").map((x, i) => (i % 2 ? h("strong", {}, x) : x));

function helpPart(p) {
  if (typeof p === "string") return h("p", {}, rich(p));
  if (Array.isArray(p)) return h("ol", { className: "steps-n" }, p.map((x) => h("li", {}, h("div", {}, rich(x)))));
  if (p.list) return h("ul", {}, p.list.map((x) => h("li", {}, rich(x))));
  if (p.names) return h("dl", { className: "terms" }, p.names.map(([k, v]) => h("div", {}, h("dt", { className: p.plain ? "" : "mono" }, k), h("dd", {}, rich(v)))));
  if (p.code) return h("div", { className: "copy" }, h("code", { className: "mono" }, p.code), h("button", { className: "quiet small", onclick: () => copy(p.code) }, t("copy")));
  if (p.flow) return h("div", { className: "flow" }, p.flow.map((x, i) => [i > 0 && h("span", { className: "arrow", "aria-hidden": "true" }, "→"), h("span", { className: "station" }, x)]));
  if (p.go) return h("p", {}, h("button", { className: "primary", onclick: () => go(p.go) }, t("hp_go", t(p.go))));
  return h("div", { className: "note " + (p.warn ? "warn" : "tip") }, h("strong", {}, t(p.warn ? "hp_warn" : "hp_tip") + ". "), rich(p.warn || p.tip));
}

function helpPage() {
  const groups = MANUAL[state.settings.language], topics = groups.flatMap(([, list]) => list);
  const open = (id) => () => go("help", () => { helpTopic = id; helpQuery = ""; });
  const card = ([id, name, text]) => h("button", { className: "topic", onclick: open(id) }, h("strong", {}, name), h("span", { className: "dim small" }, text));
  const at = topics.findIndex(([id]) => id === helpTopic);
  if (at >= 0) {
    const [id, name, text, parts] = topics[at], next = topics[at + 1];
    return h("div", { className: "page", "data-scroll": "help-" + id }, h("article", { className: "manual" },
      h("button", { className: "quiet back", onclick: open("") }, "← " + t("hp_back")),
      h("h1", {}, name), h("p", { className: "dim lead" }, text), parts.map(helpPart),
      next && h("button", { className: "topic next", onclick: open(next[0]) }, h("span", { className: "dim small" }, t("hp_next")), h("strong", {}, next[1] + " →"))));
  }
  const words = helpQuery.toLowerCase().split(/\s+/).filter(Boolean);
  const found = topics.filter((s) => { const all = JSON.stringify(s).replaceAll("**", "").toLowerCase(); return words.every((w) => all.includes(w)); });
  return h("div", { className: "page", "data-scroll": "help" },
    h("div", { className: "manual wide" },
      h("h1", {}, t("help")), h("p", { className: "dim lead" }, t("help_t")),
      h("input", { type: "text", id: "help-search", className: "search", placeholder: t("help_find"), "aria-label": t("help_find"), value: helpQuery,
        oninput: (e) => { helpQuery = e.target.value; render(); } }),
      words.length ? (found.length ? h("div", { className: "topics" }, found.map(card)) : h("p", { className: "dim" }, t("nothing")))
        : groups.map(([name, list]) => h("section", {}, h("h2", {}, name), h("div", { className: "topics" }, list.map(card))))));
}
