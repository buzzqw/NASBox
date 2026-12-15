package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Regression test for the row context menu: listRowObject must implement
// fyne.SecondaryTappable as TappedSecondary (the name the Fyne driver
// dispatches to), and its primary Tapped must forward to the owning
// list's selection — the driver delivers both buttons to the deepest
// matching object, so without forwarding, primary clicks would be lost.

func TestListRowObjectPrimaryAndSecondaryTap(t *testing.T) {
	test.NewApp()
	selected := widget.ListItemID(-1)
	list := newRowList(
		func() int { return 3 }, 120, 120,
		func(id int, row *listRow) {},
	)
	list.OnSelected = func(id widget.ListItemID) { selected = id }

	statusIcon := widget.NewIcon(theme.FileIcon())
	statusIcon.Hide()
	row := &listRow{
		icon:   widget.NewIcon(theme.FileIcon()),
		name:   widget.NewLabel("riga1"),
		meta:   widget.NewLabel(""),
		status: statusIcon,
		list:   list,
		itemID: 1,
	}
	row.contextMenu = func() []*fyne.MenuItem {
		return []*fyne.MenuItem{fyne.NewMenuItem("Voce di menu", nil)}
	}
	obj := &listRowObject{
		content: container.NewBorder(nil, nil, row.icon, container.NewHBox(statusIcon), row.name),
		row:     row,
	}
	obj.ExtendBaseWidget(obj)

	var _ fyne.SecondaryTappable = obj
	var _ fyne.Tappable = obj

	window := test.NewWindow(nil)
	window.SetContent(obj)
	window.Resize(fyne.NewSize(420, 320))

	// Primary tap must still select the row (forwarded to the list).
	test.Tap(obj)
	if selected != 1 {
		t.Fatalf("tap primario: selezione = %d, attesa 1", selected)
	}

	// Secondary tap must open the context menu popup.
	before := len(window.Canvas().Overlays().List())
	test.TapSecondary(obj)
	if after := len(window.Canvas().Overlays().List()); after <= before {
		t.Fatalf("tap secondario: nessun overlay aggiunto (%d -> %d)", before, after)
	}
}
