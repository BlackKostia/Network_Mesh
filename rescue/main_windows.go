// Command rescue is "Restore the internet" in the Start menu of Windows: it
// turns off the protection of Netmost when Netmost itself does not open. It is
// a program of its own, so that nothing that breaks Netmost breaks it too.
//
//	restore-internet.exe      asks, then asks Windows for the administrator
//	restore-internet.exe /S   no questions; the exit code tells the result
package main

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"

	"network-mesh/internal/lang"
	"network-mesh/internal/rescue"
)

var texts = map[string]map[string]string{
	"en": {
		"title":   "Restore the internet (Netmost)",
		"ask":     "Turn off the protection of Netmost and open the internet?\n\nUse this if Netmost does not open and the internet does not work. “No internet without a VPN” will be off for the whole computer and for single programs, also after a restart. Sites may see your real address.\n\nYour networks and their settings stay.",
		"done":    "Done. Netmost no longer closes the internet.\n\nIf sites still do not open, the reason is another one: check the Wi-Fi or the cable, and whether a VPN is on that does not work.",
		"nothing": "Netmost was not closing the internet, so there was nothing to turn off.\n\nCheck the Wi-Fi or the cable, and whether a VPN is on that does not work.",
		"failed":  "Not everything could be turned off. Restart the computer and open “Restore the internet” once more.\n\nIf that does not help, remove Netmost in the settings of Windows: this turns off its protection too.\n\nDetails: %v",
	},
	"uk": {
		"title":   "Повернути інтернет (Netmost)",
		"ask":     "Вимкнути захист Netmost і відкрити інтернет?\n\nЦе потрібно, якщо Netmost не відкривається, а інтернету немає. «Без VPN немає інтернету» буде вимкнено для всього комп'ютера й для окремих програм, також після перезавантаження. Сайти зможуть бачити вашу справжню адресу.\n\nВаші мережі та їхні налаштування залишаться.",
		"done":    "Готово. Netmost більше не закриває інтернет.\n\nЯкщо сайти досі не відкриваються, причина інша: перевірте Wi-Fi чи кабель і чи не ввімкнено VPN, який не працює.",
		"nothing": "Netmost не закривав інтернет, тож вимикати не було чого.\n\nПеревірте Wi-Fi чи кабель і чи не ввімкнено VPN, який не працює.",
		"failed":  "Вимкнути вдалося не все. Перезавантажте комп'ютер і відкрийте «Повернути інтернет» ще раз.\n\nЯкщо не допоможе, видаліть Netmost у параметрах Windows: разом із ним зникне і його захист.\n\nПодробиці: %v",
	},
}

func say(text string, kind uint32) int32 {
	p, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return 0
	}
	title, _ := windows.UTF16PtrFromString(texts[lang.System()]["title"])
	r, _ := windows.MessageBox(0, p, title, kind|windows.MB_SETFOREGROUND)
	return r
}

func main() {
	// The answer "yes" has been given to the copy that asked for the rights.
	arg := ""
	if len(os.Args) > 1 {
		arg = os.Args[1]
	}
	t := texts[lang.System()]
	if arg == "/S" {
		if _, err := rescue.Free(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if arg != "yes" {
		if say(t["ask"], windows.MB_YESNO|windows.MB_ICONQUESTION) != idYes {
			return
		}
		if !windows.GetCurrentProcessToken().IsElevated() {
			if err := again(); err != nil && !errors.Is(err, windows.ERROR_CANCELLED) {
				say(fmt.Sprintf(t["failed"], err), windows.MB_ICONERROR)
				os.Exit(1)
			}
			return
		}
	}
	found, err := rescue.Free()
	switch {
	case err != nil:
		say(fmt.Sprintf(t["failed"], err), windows.MB_ICONERROR)
		os.Exit(1)
	case found:
		say(t["done"], windows.MB_ICONINFORMATION)
	default:
		say(t["nothing"], windows.MB_ICONINFORMATION)
	}
}

const idYes = 6

// again starts this program as administrator. Windows asks the user.
func again() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, ptr("runas"), file, ptr("yes"), nil, windows.SW_SHOWNORMAL)
}

func ptr(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }
