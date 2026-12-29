package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"

	"network-mesh/internal/config"
	"network-mesh/internal/vault"
)

// protectService gives the key of the saved passwords to the place that is
// there before anybody signs in, because the service starts then. Without such
// a place the service still works, and the window says what it lacks.
func protectService(dir string) error {
	switch {
	case runtime.GOOS == "windows":
		return nil // the installation of the service does it
	case runtime.GOOS == "darwin" && os.Geteuid() == 0:
		return nil // the administrator's part; the user's one did it before
	}
	err := vault.Open(dir, false).Protect()
	switch {
	case errors.Is(err, vault.ErrDeclined):
		return &config.Error{Code: "no_admin"}
	case err != nil && !errors.Is(err, vault.ErrNone):
		log.Printf("key for the service: %v", err)
	}
	return nil
}

// vaultAction must run in a process of the user, whom the system may ask.
func vaultAction(dir, action string) error {
	v := vault.Open(dir, false)
	var err error
	switch action {
	case "unlock":
		err = v.Unlock()
	case "protect":
		err = v.Protect()
	case "renew":
		err = v.Renew()
	default:
		return errors.New("unknown action")
	}
	switch {
	case errors.Is(err, vault.ErrDeclined):
		return &config.Error{Code: "vault_declined"}
	case errors.Is(err, vault.ErrNone):
		return &config.Error{Code: "vault_none"}
	case errors.Is(err, vault.ErrLocked):
		return &config.Error{Code: "vault_locked"}
	case errors.Is(err, vault.ErrLost):
		return &config.Error{Code: "vault_lost"}
	}
	return err
}

// protect does in a terminal what the window does with a password prompt.
func protect(dir string) error {
	vault.Terminal = true
	v := vault.Open(dir, false)
	err := v.Protect()
	if errors.Is(err, vault.ErrNone) && v.Ready() {
		err = nil // the system has only one place, and the key is there
	}
	if err != nil {
		return err
	}
	if r, err := findRemote(dir); err == nil {
		if err := r.call("POST", "secrets/look", struct{}{}, &struct{}{}); err != nil {
			return err
		}
	}
	fmt.Println("The system keeps the key of the saved passwords.")
	return nil
}
