package main

// What the program itself says outside its pages, by language, see
// TRANSLATING.md. The pages have their texts in ui/i18n.js.

// trayText is the menu of the icon by the clock.
var trayText = map[string]map[string]string{
	"uk": {"open": "Відкрити", "mini": "Швидке вікно", "quit": "Вийти", "mode": "Режим «%s»", "status": "Підключено мереж: %d з %d"},
	"en": {"open": "Open", "mini": "Quick window", "quit": "Quit", "mode": "Mode “%s”", "status": "Networks connected: %d of %d"},
}

// notifyText are the notifications.
var notifyText = map[string]map[string]string{
	"uk": {
		"lost": "Мережа «%s» від'єдналася", "back": "Мережа «%s» знову працює", "login": "Мережа «%s» просить увійти знову",
		"key": "Вхід у мережу «%s» закінчується %s", "bridge": "Міст «%s» не працює", "expired": "Час роботи моста «%s» вийшов, його вимкнено",
		"error": "Не вдалося підключити мережу «%s»", "file": "«%s» надсилає файл: %s. Його збережено.", "spare": "До «%s» тепер веде запасний шлях: %s", "main": "До «%s» знову веде основний шлях", "noway": "До «%s» не веде жоден шлях", "update": "Доступна нова версія %s. Її можна встановити у вікні програми.",
	},
	"en": {
		"lost": "Network “%s” disconnected", "back": "Network “%s” works again", "login": "Network “%s” asks you to sign in again",
		"key": "The sign-in to “%s” expires on %s", "bridge": "Bridge “%s” does not work", "expired": "The time of bridge “%s” is up, it is off now",
		"error": "Could not connect network “%s”", "file": "“%s” sent a file: %s. It is saved.", "spare": "“%s” is now reached through a spare way: %s", "main": "“%s” is reached the main way again", "noway": "No way leads to “%s”", "update": "Version %s is available. You can install it in the program's window.",
	},
}

// menuText tells why a program did not start from the menu of the system.
var menuText = map[string]map[string]string{
	"uk": {
		"program_runs": "«%s» уже працює без правила. Закрийте програму й запустіть ще раз.",
		"snap_program": "«%s» встановлено як snap, а такі програми не можна обмежити однією мережею.",
		"not_found":    "Правила для цієї програми вже немає. Видаліть ярлик.",
		"no_program":   "Програму «%s» не знайдено.",
		"no_namespace": "Система не дозволяє дати програмі власну мережу. Встановіть Network_Mesh із пакета .deb.",
	},
	"en": {
		"program_runs": "“%s” already runs without the rule. Close it and start it again.",
		"snap_program": "“%s” is a snap, and those cannot be kept to one network.",
		"not_found":    "The rule for this program is gone. Delete the shortcut.",
		"no_program":   "The program “%s” was not found.",
		"no_namespace": "The system does not permit a network of its own for a program. Install Network_Mesh from the .deb package.",
	},
}
