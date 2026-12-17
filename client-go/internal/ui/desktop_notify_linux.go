//go:build linux

package ui

import (
	"time"

	"fyne.io/fyne/v2"
	"github.com/godbus/dbus/v5"
)

// notificationTimeout is how long desktop popups stay on screen. Fyne's
// SendNotification passes expire_timeout=0 to the freedesktop daemon, which
// means "never expire": notifications stayed on screen until dismissed by
// hand. We send the D-Bus request ourselves with an explicit 10 s timeout and
// also close the notification by id as a fallback for daemons that ignore it.
const notificationTimeout = 10 * time.Second

const (
	notificationsBus     = "org.freedesktop.Notifications"
	notificationsPath    = "/org/freedesktop/Notifications"
	notificationsAppName = "NASBox"
	notificationsIcon    = "nasbox-go"
)

func sendDesktopNotification(title, body string) {
	if sendNotificationDBus(title, body) {
		return
	}
	// Fallback (no session bus, portal-only desktop, etc.): let Fyne deliver it.
	if app := fyne.CurrentApp(); app != nil {
		app.SendNotification(&fyne.Notification{Title: title, Content: body})
	}
}

func sendNotificationDBus(title, body string) bool {
	conn, err := dbus.SessionBus()
	if err != nil {
		return false
	}
	obj := conn.Object(notificationsBus, dbus.ObjectPath(notificationsPath))
	call := obj.Call(notificationsBus+".Notify", 0,
		notificationsAppName,
		uint32(0),
		notificationsIcon,
		title,
		body,
		[]string{},
		map[string]dbus.Variant{},
		int32(notificationTimeout/time.Millisecond),
	)
	if call.Err != nil {
		return false
	}
	var id uint32
	if err := call.Store(&id); err != nil {
		return false
	}
	if id != 0 {
		time.AfterFunc(notificationTimeout, func() {
			conn, err := dbus.SessionBus()
			if err != nil {
				return
			}
			conn.Object(notificationsBus, dbus.ObjectPath(notificationsPath)).
				Call(notificationsBus+".CloseNotification", 0, id)
		})
	}
	return true
}
