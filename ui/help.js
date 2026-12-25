"use strict";
/* The manual. A string is a paragraph, a list is numbered steps, and
   {list: […]} is a list without order. **Bold** marks names of controls. */

const MANUAL = {
  uk: [
    ["start", "Перші кроки", [
      "Network_Mesh тримає одночасно кілька мереж Tailscale і з'єднує їх між собою та з іншими мережами комп'ютера. Звичайна програма Tailscale для цього не потрібна і не заважає.",
      ["Відкрийте сторінку **Мережі** й натисніть **Додати**.", "Дайте мережі назву, наприклад «Робота», і збережіть.", "Натисніть **Увійти в браузері** та увійдіть в обліковий запис цієї мережі.", "Повторіть для кожної мережі. Якщо браузер сам входить не в той обліковий запис, скопіюйте посилання й відкрийте його в приватному вікні."],
      "У кожній мережі цей комп'ютер буде окремим пристроєм. Вхід запам'ятовується, вводити його щоразу не треба.",
    ]],
    ["devices", "Мережі та пристрої", [
      "На сторінці **Мережі** ліворуч список мереж із перемикачами, праворуч пристрої вибраної мережі.",
      { list: ["**Перевірити** показує, чи відповідає пристрій і чи з'єднання пряме.", "**Під'єднатися** відкриває SSH або віддалений стіл.", "**Порт** робить порт пристрою доступним на цьому комп'ютері.", "Натискання на ім'я або адресу копіює їх."] },
      "Крапка біля назви показує стан: зелена означає, що мережа працює, жовта чекає або підключається, червона має помилку, порожнє сіре кільце означає вимкнено.",
      "Однакові імена пристроїв у різних мережах не заважають. Повна адреса з коротким іменем мережі, наприклад nas.work.tsm, завжди веде в потрібну мережу. Коротке ім'я видно під кнопкою **Змінити**.",
      "Для Headscale вкажіть адресу свого сервера в полі **Сервер керування** серед додаткових параметрів.",
    ]],
    ["sites", "Відкрити сайт через потрібну мережу", [
      ["Відкрийте сторінку **Сайти** й натисніть **Додати сайт**.", "Вставте адресу сайту. Можна вставити посилання цілком.", "Виберіть мережу, через яку його відкривати.", "Залиште ввімкненим **Працювати в браузерах цього комп'ютера** і збережіть."],
      "Після цього просто вводьте адресу у своєму браузері. Решта сайтів відкривається напряму, як раніше.",
      "Якщо сайт звичайний, тобто його немає всередині мережі, потрібен вихідний вузол. Це пристрій мережі, який дозволили використовувати як вихід в інтернет. Виберіть його в параметрах мережі.",
      "Не відкривається? Натисніть **Перевірити** біля сайту. У Firefox має бути вибрано «Використовувати налаштування проксі системи».",
    ]],
    ["bridges", "Мости між мережами", [
      "Міст дає пристроям однієї мережі доступ до чогось в іншій. Він іде через цей комп'ютер і працює, поки програма запущена.",
      { list: ["**Один порт**: наприклад, вебсторінка домашнього NAS для колег. Найпростіше і найбезпечніше.", "**Увесь пристрій**: усі порти одного пристрою.", "**Підмережу**: усі адреси за маршрутизатором. Маршрут треба схвалити в консолі першої мережі."] },
      ["Натисніть **Створити міст** і виберіть, що з'єднати.", "**Доступ отримує мережа**: звідки будуть заходити.", "**Відкривається мережа**: куди потраплятимуть.", "Вкажіть пристрій і порт та збережіть.", "Скопіюйте адресу під мостом і передайте тому, хто нею користуватиметься."],
      "В обох списках є не тільки мережі Tailscale, а й мережі самого комп'ютера: Wi-Fi, Ethernet, WireGuard, OpenVPN, ZeroTier, Docker. Пункт «Цей комп'ютер» означає їх усі.",
      "Деяким мостам потрібен дозвіл адміністратора. Тоді програма покаже кнопку **Надати доступ**, а система запитає пароль. У Windows програма при цьому один раз завантажить драйвер віртуального адаптера з сайту його розробника wintun.net.",
    ]],
    ["vpn", "WireGuard, OpenVPN і ZeroTier", [
      "Внизу списку на сторінці **Мережі** є розділ **Інші VPN**. Там можна вмикати, вимикати й налаштовувати підключення, які вже є в системі.",
      "Щоб змінити налаштування, натисніть на назву підключення, а потім **Змінити**. Список мереж можна вставити цілком, а якщо ввести адресу, програма покаже, до якої мережі вона належить. Якщо підключення увімкнено, воно перезапуститься, і програма дасть хвилину на перевірку. Натисніть **Залишити нові**, якщо все працює. Інакше попередні налаштування повернуться самі. У Windows кнопка **Налаштування** відкриває вікно або файл відповідного VPN.",
      "Нові підключення створюються у своїх програмах або в меню мережі системи. Якщо частину конфігурацій видно лише адміністратору, з'явиться кнопка **Знайти всі**.",
      "Напис «Увімкнено іншою програмою» означає, що VPN запущено, наприклад, у терміналі, і вимкнути його можна лише там. Щоб керувати ним звідси, вимкніть його там і натисніть **Додати з файлу .ovpn або .conf**. Для OpenVPN у Linux потрібен пакет network-manager-openvpn.",
      "ZeroTier вмикається цілком, з усіма своїми мережами. Щоб з'єднати таку мережу з Tailscale, увімкніть її та створіть міст. Щоб приєднатися до мережі або вийти з неї, натисніть на **ZeroTier** у списку. Потрібен пароль адміністратора.",
    ]],
    ["limits", "Обмежити міст", [
      "У вікні моста можна вибрати:",
      { list: ["**Хто може користуватися**: усі або лише вибрані пристрої та адреси. Решті міст відмовить.", "**Час роботи**: 1, 2, 8 або 24 години. Потім міст вимкнеться сам."] },
      "Кнопка **Журнал** біля моста показує, хто, коли й куди під'єднувався, скільки передав і кому відмовлено. Журнал зберігається, поки програма запущена.",
    ]],
    ["remote", "SSH і віддалений стіл", [
      ["На сторінці **Мережі** знайдіть пристрій і натисніть **Під'єднатися**.", "Виберіть SSH або віддалений стіл Windows.", "Вкажіть користувача, якщо він інший, ніж на цьому комп'ютері. Програма його запам'ятає."],
      "Відкриється звичайна програма комп'ютера. У Linux для віддаленого стола потрібен freerdp або Remmina, у Windows усе вже є.",
      "На самому пристрої SSH або віддалений стіл мають бути ввімкнені.",
    ]],
    ["ports", "Локальні порти", [
      "Локальний порт робить порт далекого пристрою доступним на цьому комп'ютері за адресою 127.0.0.1. Це зручно для баз даних та інших програм, які не вміють працювати з проксі.",
      "Приклад: порт 15432 на цьому комп'ютері веде на порт 5432 пристрою db. У програмі вкажіть 127.0.0.1:15432.",
    ]],
    ["modes", "Режими", [
      "Режим одним натисканням вмикає вибрані мережі, мости, сайти та порти, а решту вимикає.",
      ["Увімкніть усе, що потрібно, наприклад, для роботи.", "На сторінці **Режими** натисніть **Створити режим**. Усе ввімкнене вже буде позначене.", "Дайте назву і збережіть."],
      "Режими можна вмикати й із меню значка в треї.",
    ]],
    ["map", "Карта", [
      "**Карта** показує мережі, пристрої та мости разом. Зелена лінія означає, що міст працює, жовта, що він чогось чекає, червона, що сталася помилка. Натисніть на міст, щоб перевірити його.",
    ]],
    ["check", "Щось не працює", [
      ["Відкрийте сторінку **Діагностика** й натисніть **Перевірити все**.", "Подивіться на перший червоний рядок. Він каже, де обрив і що зробити.", "Окрему адресу можна перевірити кнопкою **Перевірити адресу**."],
      "Найчастіші причини:",
      { list: ["**Порт закритий**: пристрій працює, але програма на ньому не запущена.", "**Порт не відповідає**: заважає брандмауер пристрою або правила доступу мережі.", "**У мережі немає такого пристрою**: помилка в назві, інша мережа або не схвалено маршрут підмережі.", "**Потрібен вхід**: закінчився ключ. Увійдіть знову на сторінці **Мережі**."] },
    ]],
    ["auto", "Трей, автозапуск і служба", [
      "Усе це на сторінці **Налаштування**:",
      { list: ["**Згортати в трей**: після закриття вікна мережі й мости працюють далі.", "**Запускати під час входу**: програма стартує сама, згорнутою.", "**Працювати як служба**: мережі підключаються разом із системою, навіть якщо ніхто не увійшов. Зручно для комп'ютера, який тримає мости постійно.", "**Сповіщення**: програма скаже, коли мережа або міст перестали працювати."] },
      "У GNOME значок у треї з'являється лише з розширенням AppIndicator.",
    ]],
    ["backup", "Резервна копія і новий комп'ютер", [
      ["У **Налаштуваннях** натисніть **Зберегти копію**.", "На іншому комп'ютері встановіть програму та натисніть **Відновити з копії**.", "Увійдіть у кожну мережу."],
      "Входів у копії немає навмисно: два комп'ютери не можуть бути одним пристроєм. У файлі є адреси та назви ваших мереж, тому не викладайте його у відкритий доступ.",
    ]],
    ["update", "Оновлення", [
      "Коли виходить нова версія, програма показує сповіщення і смугу з кнопкою **Встановити**. Вона завантажить версію з GitHub, перевірить файл, попросить пароль адміністратора й відкриється вже оновленою. Мережі та налаштування лишаються.",
      "Перевірити самостійно можна в **Налаштуваннях**. Там же вимикається стеження за оновленнями.",
    ]],
    ["safe", "Безпека", [
      { list: ["Міст відкриває доступ усім, кого пускають правила першої мережі. Якщо треба вужче, обмежте його.", "У другій мережі всі з'єднання моста виглядають як з'єднання цього комп'ютера.", "Адреса 0.0.0.0 у локальному порту відкриває його всім у вашій локальній мережі.", "Паролі SSH і віддаленого стола програма не бачить, а ключі авторизації на диск не записує."] },
    ]],
  ],
  en: [
    ["start", "First steps", [
      "Network_Mesh keeps several Tailscale networks connected at once and links them with each other and with other networks of the computer. The ordinary Tailscale program is not needed and does not get in the way.",
      ["Open the **Networks** page and press **Add**.", "Give the network a name, for example “Work”, and save.", "Press **Sign in with browser** and sign in to that network's account.", "Repeat for every network. If the browser picks the wrong account by itself, copy the link and open it in a private window."],
      "This computer is a separate device in each network. The sign-in is remembered.",
    ]],
    ["devices", "Networks and devices", [
      "The **Networks** page has your networks with switches on the left and the devices of the chosen network on the right.",
      { list: ["**Test** shows whether a device answers and whether the connection is direct.", "**Connect** opens SSH or remote desktop.", "**Port** makes a port of the device available on this computer.", "Click a name or an address to copy it."] },
      "The dot next to a name shows the state: green works, yellow waits or connects, red has an error, an empty gray ring is off.",
      "Devices with the same name in different networks are fine. A full address with the network's short name, such as nas.work.tsm, always leads to the right network. You find the short name under **Edit**.",
      "For Headscale, enter your server's address as **Control server** among the additional options.",
    ]],
    ["sites", "Open a site through a chosen network", [
      ["Open the **Sites** page and press **Add site**.", "Paste the site's address. A whole link works too.", "Choose the network to open it through.", "Leave **Work in this computer's browsers** on and save."],
      "Then just type the address in your browser. All other sites open directly, as before.",
      "An ordinary site that is not inside the network needs an exit node: a device of the network that is allowed to be its way out to the internet. Choose it in the network's options.",
      "It does not open? Press **Test** next to the site. Firefox must be set to “Use system proxy settings”.",
    ]],
    ["bridges", "Bridges between networks", [
      "A bridge gives devices of one network access to something in another. It goes through this computer and works while the program runs.",
      { list: ["**One port**: for example, the web page of your home NAS for colleagues. The simplest and safest.", "**Whole device**: all ports of one device.", "**Subnet**: all addresses behind a router. The route has to be approved in the console of the first network."] },
      ["Press **Create bridge** and choose what to connect.", "**Network that gets access**: where people come from.", "**Network being opened**: where they get to.", "Enter the device and port, and save.", "Copy the address under the bridge and give it to whoever will use it."],
      "Both lists hold not only Tailscale networks but also networks of the computer itself: Wi-Fi, Ethernet, WireGuard, OpenVPN, ZeroTier, Docker. “This computer” means all of them.",
      "Some bridges need an administrator. The program then shows **Allow**, and the system asks for the password. On Windows the program then downloads the driver of the virtual adapter once from its author's site, wintun.net.",
    ]],
    ["vpn", "WireGuard, OpenVPN and ZeroTier", [
      "**Other VPNs** at the end of the list on the **Networks** page turns connections of the system on and off and changes their settings.",
      "To change the settings, press the name of a connection and then **Edit**. You can paste a whole list of networks, and if you type an address, the program shows which network it belongs to. If the connection is on, it starts again, and you have a minute to check it. Press **Keep the new ones** if everything works. Otherwise the old settings return by themselves. On Windows **Settings** opens the window or file of that VPN.",
      "New connections are made in their own programs or in the system's network menu. If only the administrator can see some configurations, there is a button **Find all**.",
      "“Turned on by another program” means that the VPN was started, for example, in a terminal and can only be turned off there. To control it from here, turn it off there and press **Add a .ovpn or .conf file**. OpenVPN on Linux needs the package network-manager-openvpn.",
      "ZeroTier is turned on as a whole, with all its networks. To link such a network with Tailscale, turn it on and create a bridge. To join or leave a network, press **ZeroTier** in the list. It needs the administrator's password.",
    ]],
    ["limits", "Limit a bridge", [
      "In the bridge's window you can choose:",
      { list: ["**Who may use it**: everyone, or only chosen devices and addresses. The bridge refuses the rest.", "**Working time**: 1, 2, 8 or 24 hours. Then the bridge turns itself off."] },
      "**Log** next to a bridge shows who connected, when and where to, how much was transferred and who was refused. The log lasts as long as the program runs.",
    ]],
    ["remote", "SSH and remote desktop", [
      ["Find the device on the **Networks** page and press **Connect**.", "Choose SSH or Windows remote desktop.", "Enter the user if it differs from the one on this computer. The program remembers it."],
      "An ordinary program of the computer opens. On Linux, remote desktop needs freerdp or Remmina; Windows has everything already.",
      "SSH or remote desktop must be turned on on the device itself.",
    ]],
    ["ports", "Local ports", [
      "A local port makes a port of a distant device available on this computer at 127.0.0.1. That helps with databases and other programs that can't use a proxy.",
      "Example: port 15432 on this computer leads to port 5432 of the device db. In your program, enter 127.0.0.1:15432.",
    ]],
    ["modes", "Modes", [
      "A mode turns on the chosen networks, bridges, sites and ports with one click and turns off the rest.",
      ["Turn on everything you need, for example for work.", "Press **Create mode** on the **Modes** page. What is on is already ticked.", "Give it a name and save."],
      "The tray icon's menu has the modes too.",
    ]],
    ["map", "Map", [
      "The **Map** shows networks, devices and bridges together. A green line means that the bridge works, a yellow one that it waits for something, a red one that there is an error. Click a bridge to test it.",
    ]],
    ["check", "Something does not work", [
      ["Open the **Diagnostics** page and press **Check everything**.", "Look at the first red line. It says where the way breaks and what to do.", "**Check an address** tests a single address."],
      "The most common causes:",
      { list: ["**The port is closed**: the device works, but the program on it is not running.", "**The port does not answer**: the device's firewall or the network's access rules block it.", "**No such device in the network**: a typo, a different network, or a subnet route that is not approved.", "**Sign-in needed**: the key has expired. Sign in again on the **Networks** page."] },
    ]],
    ["auto", "Tray, automatic start and service", [
      "All of this is on the **Settings** page:",
      { list: ["**Hide in the tray**: networks and bridges keep working after you close the window.", "**Start at login**: the program starts by itself, hidden.", "**Run as a service**: networks connect together with the system, even if nobody has logged in. Good for a computer that keeps bridges up all the time.", "**Notifications**: the program tells you when a network or bridge stops working."] },
      "GNOME shows the tray icon only with the AppIndicator extension.",
    ]],
    ["backup", "Backup and a new computer", [
      ["Press **Save a backup** in **Settings**.", "Install the program on the other computer and press **Restore a backup**.", "Sign in to every network."],
      "The backup holds no sign-ins on purpose: two computers can't be one device. The file does contain addresses and names of your networks, so don't make it public.",
    ]],
    ["update", "Updates", [
      "When there is a new version, the program shows a notification and a bar with **Install**. It downloads the version from GitHub, checks the file, asks for the administrator's password and opens again updated. Networks and settings stay.",
      "You can look for updates yourself in **Settings**, and turn off watching for them there.",
    ]],
    ["safe", "Safety", [
      { list: ["A bridge is open to everyone whom the first network's rules let through. Limit it if that is too many.", "In the second network, all connections of a bridge look like this computer's.", "The address 0.0.0.0 for a local port opens it to everyone on your local network.", "The program never sees SSH and remote desktop passwords, and does not write auth keys to disk."] },
    ]],
  ],
};

let helpQuery = "";
const openHelp = new Set(["start"]);
const rich = (s) => s.split("**").map((x, i) => (i % 2 ? h("strong", {}, x) : x));

function helpPart(p) {
  if (typeof p === "string") return h("p", {}, rich(p));
  return h(Array.isArray(p) ? "ol" : "ul", {}, (p.list || p).map((x) => h("li", {}, rich(x))));
}

function helpPage() {
  const q = helpQuery.trim().toLowerCase();
  const found = MANUAL[state.settings.language].filter((s) => !q || JSON.stringify(s).replaceAll("**", "").toLowerCase().includes(q));
  return h("div", { className: "page", "data-scroll": "help" },
    h("div", { className: "head" }, h("div", { className: "grow" }, h("h1", {}, t("help")), h("p", { className: "dim" }, t("help_t"))),
      h("input", { type: "text", id: "help-search", className: "search", placeholder: t("help_find"), "aria-label": t("help_find"), value: helpQuery,
        oninput: (e) => { helpQuery = e.target.value; render(); } })),
    h("div", { className: "manual" },
      found.map(([id, title, parts]) => h("details", { className: "item", open: q ? true : openHelp.has(id),
        ontoggle: (e) => { if (!q) openHelp[e.target.open ? "add" : "delete"](id); } }, h("summary", {}, title), h("div", {}, parts.map(helpPart)))),
      !found.length && h("p", { className: "dim" }, t("nothing"))));
}
