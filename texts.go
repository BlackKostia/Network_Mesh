package main

// What the program itself says outside its pages, by language, see
// TRANSLATING.md. The pages have their texts in ui/i18n.js.

// trayText is the menu of the icon by the clock.
var trayText = map[string]map[string]string{
	"uk": {"open": "Відкрити", "mini": "Швидке вікно", "quit": "Вийти", "mode": "Режим «%s»", "status": "Підключено мереж: %d з %d", "todo": "Потребує уваги: %s", "sites": "Спостереження за сайтами ввімкнено"},
	"en": {"open": "Open", "mini": "Quick window", "quit": "Quit", "mode": "Mode “%s”", "status": "Networks connected: %d of %d", "todo": "Needs attention: %s", "sites": "Site history is on"},
}

// notifyText are the notifications.
var notifyText = map[string]map[string]string{
	"uk": {
		"lost": "Мережа «%s» від'єдналася", "back": "Мережа «%s» знову працює", "login": "Мережа «%s» просить увійти знову",
		"key": "Вхід у мережу «%s» закінчується %s", "bridge": "Міст «%s» не працює", "expired": "Час роботи моста «%s» вийшов, його вимкнено",
		"error": "Не вдалося підключити мережу «%s»", "file": "«%s» надсилає файл: %s. Його збережено.", "spare": "До «%s» тепер веде запасний шлях: %s", "main": "До «%s» знову веде основний шлях", "noway": "До «%s» не веде жоден шлях", "update": "Доступна нова версія %s. Її можна встановити у вікні програми.",
		"vpn_lost":         "VPN «%s» обірвався. Програма повертає його.",
		"vpn_lost_open":    "VPN «%s» обірвався. Доки він не повернеться, інтернет іде без нього.",
		"vpn_lost_closed":  "VPN «%s» обірвався. Доки він не повернеться, інтернет закрито.",
		"vpn_stuck":        "VPN «%s» обірвався. Увімкніть його знову, якщо він потрібен.",
		"vpn_stuck_open":   "VPN «%s» обірвався. Тепер інтернет іде без нього.",
		"vpn_stuck_closed": "VPN «%s» обірвався. Інтернет закрито, доки ви не ввімкнете його знову.",
		"vpn_back":         "VPN «%s» знову працює",
		"vpn_login":        "VPN «%s» обірвався й просить увійти знову",
		"vpn_silent":       "VPN «%s» увімкнено, але його сервер не відповідає",
		"vpn_answers":      "Сервер VPN «%s» знову відповідає",
		"shut":             "«%s» не відкривається", "opens": "«%s» знову відкривається",
	},
	"en": {
		"lost": "Network “%s” disconnected", "back": "Network “%s” works again", "login": "Network “%s” asks you to sign in again",
		"key": "The sign-in to “%s” expires on %s", "bridge": "Bridge “%s” does not work", "expired": "The time of bridge “%s” is up, it is off now",
		"error": "Could not connect network “%s”", "file": "“%s” sent a file: %s. It is saved.", "spare": "“%s” is now reached through a spare way: %s", "main": "“%s” is reached the main way again", "noway": "No way leads to “%s”", "update": "Version %s is available. You can install it in the program's window.",
		"vpn_lost":         "VPN “%s” broke off. The program is bringing it back.",
		"vpn_lost_open":    "VPN “%s” broke off. Until it is back, the internet goes without it.",
		"vpn_lost_closed":  "VPN “%s” broke off. Until it is back, the internet is closed.",
		"vpn_stuck":        "VPN “%s” broke off. Turn it on again if you need it.",
		"vpn_stuck_open":   "VPN “%s” broke off. The internet now goes without it.",
		"vpn_stuck_closed": "VPN “%s” broke off. The internet is closed until you turn it on again.",
		"vpn_back":         "VPN “%s” works again",
		"vpn_login":        "VPN “%s” broke off and asks you to sign in again",
		"vpn_silent":       "VPN “%s” is on, but its server does not answer",
		"vpn_answers":      "The server of VPN “%s” answers again",
		"shut":             "“%s” does not open", "opens": "“%s” opens again",
	},
}

// menuText tells why a program did not start from the menu of the system.
var menuText = map[string]map[string]string{
	"uk": {
		"program_runs": "«%s» уже працює без правила. Закрийте програму й запустіть ще раз.",
		"snap_program": "«%s» встановлено як snap, а такі програми не можна обмежити однією мережею.",
		"not_found":    "Правила для цієї програми вже немає. Видаліть ярлик.",
		"no_program":   "Програму «%s» не знайдено.",
		"no_namespace": "Система не дозволяє дати програмі власну мережу. Встановіть Netmost із пакета .deb.",
	},
	"en": {
		"program_runs": "“%s” already runs without the rule. Close it and start it again.",
		"snap_program": "“%s” is a snap, and those cannot be kept to one network.",
		"not_found":    "The rule for this program is gone. Delete the shortcut.",
		"no_program":   "The program “%s” was not found.",
		"no_namespace": "The system does not permit a network of its own for a program. Install Netmost from the .deb package.",
	},
}
