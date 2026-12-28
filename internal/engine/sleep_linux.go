package engine

import (
	"os"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

// watchSleep gives the devices back to the router before the computer sleeps.
// While a router sends devices here, systemd waits with sleeping until this
// program lets go of its lock, 5 seconds at most.
func (m *Manager) watchSleep() {
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return
	}
	defer bus.Close()
	if bus.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.login1.Manager"), dbus.WithMatchMember("PrepareForSleep"), dbus.WithMatchSender("org.freedesktop.login1")) != nil {
		return
	}
	signals := make(chan *dbus.Signal, 4)
	bus.Signal(signals)
	login := bus.Object("org.freedesktop.login1", "/org/freedesktop/login1")
	var lock *os.File
	hold := func(on bool) {
		if on == (lock != nil) {
			return
		}
		if !on {
			lock.Close()
			lock = nil
			return
		}
		var fd dbus.UnixFD
		if login.Call("org.freedesktop.login1.Manager.Inhibit", 0, "sleep", "Network_Mesh", "The router takes its devices back", "delay").Store(&fd) == nil {
			syscall.CloseOnExec(int(fd))
			lock = os.NewFile(uintptr(fd), "inhibit")
		}
	}
	defer hold(false)
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	asleep := false
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
			hold(!asleep && m.sendsDevices())
		case s, ok := <-signals:
			if !ok {
				return
			}
			if s.Name != "org.freedesktop.login1.Manager.PrepareForSleep" || len(s.Body) != 1 {
				continue
			}
			// Any program may send a signal of that name to this one.
			var owner string
			if bus.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, "org.freedesktop.login1").Store(&owner) != nil || s.Sender != owner {
				continue
			}
			if asleep, _ = s.Body[0].(bool); asleep {
				m.fallAsleep(4500 * time.Millisecond)
				hold(false)
			} else {
				m.wakeUp()
			}
		}
	}
}
