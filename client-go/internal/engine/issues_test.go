package engine

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestIsolateBatchFindsTheBadFilesAndTransfersTheRest(t *testing.T) {
	Issues = &issueBook{issues: map[string]*Issue{}, now: time.Now}
	paths := make([]string, 40)
	for index := range paths {
		paths[index] = fmt.Sprintf("f%02d", index)
	}
	var done []string
	err := isolateBatch(paths, PhaseUpload, 100, func(batch []string) error {
		for _, path := range batch {
			if path == "f07" || path == "f31" {
				return errors.New("permission denied: " + path)
			}
		}
		done = append(done, batch...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(done) != 38 {
		t.Fatalf("38 good files must be transferred, got %d", len(done))
	}
	issues := Issues.Snapshot()
	if len(issues) != 2 || issues[0].Path != "f07" && issues[1].Path != "f07" {
		t.Fatalf("issues: %+v", issues)
	}
}

func TestIsolateBatchAbortsOnGlobalFailures(t *testing.T) {
	Issues = &issueBook{issues: map[string]*Issue{}, now: time.Now}
	calls := 0
	err := isolateBatch([]string{"a", "b", "c"}, PhaseDownload, 50, func([]string) error {
		calls++
		return errors.New("ssh: exit status 255: Connection refused")
	})
	if err == nil || calls != 1 || Issues.Count() != 0 {
		t.Fatalf("global failure must abort at once: err=%v calls=%d issues=%d", err, calls, Issues.Count())
	}
}

func TestIsolateBatchReturnsUnexaminedLeftover(t *testing.T) {
	Issues = &issueBook{issues: map[string]*Issue{}, now: time.Now}
	leftover, err := isolateBatchWithRemaining([]string{"a", "b", "c", "d"}, PhaseUpload, 1, func([]string) error {
		return errors.New("permission denied")
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(leftover) == 0 {
		t.Fatal("il budget esaurito ha perso i batch non esaminati")
	}
}

func TestIssueBackoffAndHeld(t *testing.T) {
	clock := time.Unix(1000, 0)
	book := &issueBook{issues: map[string]*Issue{}, now: func() time.Time { return clock }}
	book.BeginPass()
	book.Report("docs/a.txt", PhaseUpload, "boom")
	if !book.Waiting("docs/a.txt") {
		t.Fatal("a failed file waits for its retry delay")
	}
	clock = clock.Add(61 * time.Second)
	if book.Waiting("docs/a.txt") {
		t.Fatal("after one minute it is tried again")
	}
	book.Report("docs/a.txt", PhaseUpload, "boom")
	if got := book.Snapshot()[0].NextTry.Sub(clock); got != 2*time.Minute {
		t.Fatalf("second failure waits 2 minutes, got %v", got)
	}
	book.Report("locked", PhaseRead, "in uso")
	if !book.Held("locked") || !book.Held("locked/inner.txt") || book.Held("lockedx") {
		t.Fatal("held covers the path and what is below it, nothing else")
	}
	book.BeginPass()
	book.EndPass() // the read problem was not seen again: the file is readable
	if book.Held("locked") || book.Count() != 1 {
		t.Fatalf("read problems disappear by themselves: %+v", book.Snapshot())
	}
}

func TestPendingDeletesFoldersAreGroupedAndSorted(t *testing.T) {
	book := &pendingBook{}
	var paths []string
	for index := 0; index < 5; index++ {
		paths = append(paths, fmt.Sprintf("SADE/SADE/images/%d.png", index))
	}
	paths = append(paths, "Docs/a.txt", "Docs/b.txt", "single.txt")
	book.Set(paths)
	folders := book.Folders(2)
	if len(folders) != 2 || folders[0].Folder != "SADE/SADE" || folders[0].Count != 5 || folders[1].Folder != "Docs/a.txt" && folders[1].Folder != "Docs" {
		t.Fatalf("folders: %+v", folders)
	}
}

// Regression 1.33.6: a waiting file that a full pass neither retried nor
// cleared kept a NextTry in the past, so the retry timer fired at once after
// every pass and the laptop exported the full manifest every ~20 s all night.
func TestExpireUntouchedDropsStaleDueIssues(t *testing.T) {
	clock := time.Unix(10_000, 0)
	book := &issueBook{issues: map[string]*Issue{}, now: func() time.Time { return clock }}
	book.BeginPass()
	book.Report("stale.txt", PhaseDownload, "boom")
	book.Report("retried.txt", PhaseUpload, "boom")
	book.Report("notyet.txt", PhaseUpload, "boom")
	book.Report("notyet.txt", PhaseUpload, "boom") // 2 attempts: waits 2 minutes
	book.Report("locked", PhaseRead, "in uso")
	book.EndPass()

	clock = clock.Add(90 * time.Second) // stale/retried due, notyet still waiting
	book.BeginPass()
	book.Report("retried.txt", PhaseUpload, "boom again") // the pass touched it
	book.Report("locked", PhaseRead, "in uso")
	book.EndPass()
	book.ExpireUntouched()

	got := map[string]bool{}
	for _, issue := range book.Snapshot() {
		got[issue.Path] = true
	}
	if got["stale.txt"] {
		t.Fatal("a due issue the full pass did not touch must be forgotten")
	}
	if !got["retried.txt"] || !got["notyet.txt"] || !got["locked"] {
		t.Fatalf("touched, not-yet-due and read issues must stay: %v", got)
	}
	if next, ok := book.NextRetry(); !ok || !next.After(clock) {
		t.Fatalf("NextRetry must be in the future after expiry, got %v %v", next, ok)
	}
}

func TestScheduleIssueRetryNeverFiresImmediately(t *testing.T) {
	old := Issues
	defer func() { Issues = old }()
	clock := time.Unix(20_000, 0)
	Issues = &issueBook{issues: map[string]*Issue{}, now: func() time.Time { return clock }}
	Issues.Report("x", PhaseUpload, "boom")
	clock = clock.Add(time.Hour) // NextTry is now far in the past

	saved := minIssueRetryDelay
	minIssueRetryDelay = 200 * time.Millisecond
	defer func() { minIssueRetryDelay = saved }()

	r := &Runner{dirty: map[string]bool{}, wake: make(chan struct{}, 1)}
	r.scheduleIssueRetry()
	time.Sleep(50 * time.Millisecond)
	r.mu.Lock()
	early := r.dirty[""]
	r.mu.Unlock()
	if early {
		t.Fatal("a past NextTry must not trigger a full pass immediately")
	}
	time.Sleep(300 * time.Millisecond)
	r.mu.Lock()
	late := r.dirty[""]
	r.mu.Unlock()
	if !late {
		t.Fatal("the retry pass must still be scheduled after the minimum delay")
	}
}
