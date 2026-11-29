package ui

import (
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"

	"nasbox-go/internal/transfer"
)

// TestBannerHasStableSizeAcrossStatuses guards against the "balletto": a long
// reason or the banner button used to grow the card every time a pass started,
// moving the cards underneath out from under the pointer. It also keeps the
// hero compact so Strumenti avanzati fits on a 760 px high window.
func TestBannerHasStableSizeAcrossStatuses(t *testing.T) {
	c := newTestClient(t)
	banner := c.homeBox.Objects[0]
	sizeOf := func(level statusLevel, reason string) fyne.Size {
		c.applyStatusUI(level, reason)
		c.window.Canvas().Capture() // force the canvas to lay out the new content
		return banner.Size()
	}
	for _, size := range []fyne.Size{
		{Width: 1180, Height: 800},
		{Width: 1008, Height: 760},
	} {
		c.window.Resize(size)
		ok := sizeOf(statusOK, "Sincronizzato: ↑ 0 caricamenti · ↓ 0 download · × 0 eliminazioni, 0 conflitti")
		running := sizeOf(statusProgress, "Sto verificando le differenze con il NAS (2s trascorsi)…")
		if ok != running {
			t.Fatalf("a %v il banner cambia dimensione tra stati: %v → %v", size, ok, running)
		}
		if again := sizeOf(statusOK, "Sincronizzato: ↑ 0 caricamenti · ↓ 0 download · × 0 eliminazioni, 0 conflitti"); again != ok {
			t.Fatalf("a %v il banner non torna alla dimensione iniziale: %v → %v", size, ok, again)
		}
		if ok.Height > 104 {
			t.Fatalf("a %v il banner e' troppo alto (%v): con Strumenti avanzati la pagina costringe a scrollare", size, ok)
		}
	}
}

func TestOKIsHeldAndCancelledWhenAnotherPassStarts(t *testing.T) {
	c := newTestClient(t)
	c.okHoldOverride = 40 * time.Millisecond
	var applied atomic.Int32

	// "synced" then, within the hold, a new pass: the first one must never show.
	c.holdOK(func() { applied.Add(1) })
	c.cancelOK()
	time.Sleep(120 * time.Millisecond)
	if applied.Load() != 0 {
		t.Fatal("un nuovo passaggio entro l'attesa deve annullare lo stato \"sincronizzato\"")
	}

	// Due "synced" ravvicinati: ne scatta uno solo.
	c.holdOK(func() { applied.Add(1) })
	c.holdOK(func() { applied.Add(1) })
	time.Sleep(150 * time.Millisecond)
	if applied.Load() != 1 {
		t.Fatalf("attesa mancata: applicato %d volte, atteso 1", applied.Load())
	}
}

func TestIdenticalStatusIsNotRedrawn(t *testing.T) {
	c := newTestClient(t)
	c.applyStatus(statusProgress, "in corso")
	c.statusMu.Lock()
	known, level := c.statusKnown, c.lastStatusLevel
	c.statusMu.Unlock()
	if !known || level != statusProgress {
		t.Fatal("lo stato applicato va ricordato")
	}
	// Lo stesso stato due volte di fila non deve ridisegnare il banner.
	c.bannerTitle.SetText("marcatore")
	c.applyStatus(statusProgress, "in corso")
	if c.bannerTitle.Text != "marcatore" {
		t.Fatal("uno stato identico ha ridisegnato il banner (lampeggio)")
	}
	c.applyStatus(statusOK, "tutto a posto")
	if c.bannerTitle.Text == "marcatore" {
		t.Fatal("uno stato diverso deve aggiornare il banner")
	}
}

func TestTransferCardAppearsOnlyForTransfersThatLast(t *testing.T) {
	c := newTestClient(t)
	progress := transfer.Progress{File: "a.txt", Percent: 40, Total: 1}

	c.renderProgress(progress)
	if c.transferCard.Visible() {
		t.Fatal("un trasferimento appena iniziato non deve far comparire la scheda")
	}
	c.progressSince = time.Now().Add(-2 * transferCardDelay)
	c.renderProgress(progress)
	if !c.transferCard.Visible() {
		t.Fatal("un trasferimento che dura deve mostrare la scheda")
	}
	progress.Finished = true
	c.renderProgress(progress)
	if !c.progressSince.IsZero() {
		t.Fatal("a trasferimento finito il timer parte da capo")
	}
}

func TestTrayIconIsSetOnlyWhenTheStateChanges(t *testing.T) {
	c := newTestClient(t)
	c.setTrayIcon("synced")
	c.trayIconState = "synced"
	c.setTrayIcon("synced") // identico: non deve rifare nulla
	c.setTrayIcon("syncing")
	if c.trayIconState != "syncing" {
		t.Fatalf("stato icona = %q", c.trayIconState)
	}
}
