//go:build !linux

package ui

import "fyne.io/fyne/v2"

func sendDesktopNotification(title, body string) {
	if app := fyne.CurrentApp(); app != nil {
		app.SendNotification(&fyne.Notification{Title: title, Content: body})
	}
}
