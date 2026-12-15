package ui

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"nasbox-go/internal/remote"
	"nasbox-go/internal/state"
)

func TestSearchHitsFromRemotePreservesServerOrder(t *testing.T) {
	hits := searchHitsFromRemote([]remote.SearchEntry{
		{Path: "Documenti/preventivo.txt", Digest: "a", Size: 100, MTimeNS: 500},
		{Path: "Archivio/preventivo.pdf", Digest: "b", Size: 200, MTimeNS: 900},
	})
	if len(hits) != 2 || hits[0].Path != "Documenti/preventivo.txt" || hits[1].Path != "Archivio/preventivo.pdf" {
		t.Fatalf("order not preserved: %+v", hits)
	}
	if hits[0].Size != 100 || hits[0].MTime != 500 || hits[1].MTime != 900 {
		t.Fatalf("fields not mapped: %+v", hits)
	}
}

func TestApplySearchOutcomeReplacesLocalWithServer(t *testing.T) {
	local := []searchHit{{Path: "locale/preventivo.txt", Size: 1, MTime: 10}}
	server := searchHitsFromRemote([]remote.SearchEntry{
		{Path: "NAS/preventivo.txt", Size: 2, MTimeNS: 20},
		{Path: "NAS/altro.txt", Size: 3, MTimeNS: 30},
	})
	hits, status := applySearchOutcome(7, local, searchOutcome{generation: 7, hits: server})
	if status != searchApplied {
		t.Fatalf("status = %v", status)
	}
	if len(hits) != 2 || hits[0].Path != "NAS/preventivo.txt" || hits[1].Path != "NAS/altro.txt" {
		t.Fatalf("server hits must replace local results: %+v", hits)
	}
	if hits[0].MTime != 20 || hits[0].Size != 2 {
		t.Fatalf("server fields = %+v", hits[0])
	}
}

func TestApplySearchOutcomeIgnoresStaleGeneration(t *testing.T) {
	local := []searchHit{{Path: "locale/preventivo.txt", Size: 1, MTime: 10}}
	server := []searchHit{{Path: "NAS/vecchio.txt", Size: 2, MTime: 20}}
	hits, status := applySearchOutcome(9, local, searchOutcome{generation: 8, hits: server})
	if status != searchStale {
		t.Fatalf("status = %v", status)
	}
	if len(hits) != 1 || hits[0].Path != "locale/preventivo.txt" {
		t.Fatalf("stale response changed results: %+v", hits)
	}
}

func TestApplySearchOutcomeKeepsLocalOnError(t *testing.T) {
	local := []searchHit{{Path: "locale/preventivo.txt", Size: 1, MTime: 10}}
	for _, err := range []error{remote.ErrSearchUnsupported, errors.New("ssh: timeout")} {
		hits, status := applySearchOutcome(3, local, searchOutcome{generation: 3, err: err})
		if status != searchFailed {
			t.Fatalf("status = %v for %v", status, err)
		}
		if len(hits) != 1 || hits[0].Path != "locale/preventivo.txt" {
			t.Fatalf("error %v changed local results: %+v", err, hits)
		}
	}
}

func TestRunSearchUsesLocalIndexWhenServerSearchIsDisabledInTests(t *testing.T) {
	c := newTestClient(t)
	c.searchIdx.entries = map[string]state.EntryState{
		"Documenti/preventivo.txt": {Digest: "a", Size: 10, MTimeNS: 100},
	}
	c.searchIdx.at = time.Now()
	c.searchEntry.SetText("preventivo")
	c.runSearch()
	if len(c.searchHits) != 1 || c.searchHits[0].Path != "Documenti/preventivo.txt" {
		t.Fatalf("local fallback hits = %+v", c.searchHits)
	}
	if c.searchInfo == nil || !strings.Contains(c.searchInfo.Text, "1") {
		t.Fatalf("info = %q", c.searchInfo.Text)
	}
}

func TestRunSearchCoalescesServerQueriesAndIgnoresStale(t *testing.T) {
	c := newTestClient(t)
	c.searchIdx.entries = map[string]state.EntryState{
		"locale.txt": {Digest: "a", Size: 1, MTimeNS: 10},
	}
	c.searchIdx.at = time.Now()

	oldDisable := disableBackgroundLoads
	disableBackgroundLoads = false
	t.Cleanup(func() {
		if c.searchTimer != nil {
			c.searchTimer.Stop()
		}
		disableBackgroundLoads = oldDisable
	})
	oldSearch := searchClientSearch
	t.Cleanup(func() { searchClientSearch = oldSearch })
	oldDispatch := searchDispatch
	applied := make(chan struct{}, 8)
	searchDispatch = func(fn func()) {
		fn()
		applied <- struct{}{}
	}
	t.Cleanup(func() { searchDispatch = oldDispatch })

	firstStarted := make(chan struct{})
	thirdStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	releaseThird := make(chan struct{})
	var mu sync.Mutex
	calls := []string{}
	active, maxActive := 0, 0
	searchClientSearch = func(_ *remote.Client, query string, _ int) ([]remote.SearchEntry, error) {
		mu.Lock()
		calls = append(calls, query)
		callIndex := len(calls)
		active++
		if active > maxActive {
			maxActive = active
		}
		mu.Unlock()
		defer func() {
			mu.Lock()
			active--
			mu.Unlock()
		}()
		switch callIndex {
		case 1:
			close(firstStarted)
			<-releaseFirst
			return []remote.SearchEntry{{Path: "stale/first.txt", Size: 1, MTimeNS: 1}}, nil
		case 2:
			close(thirdStarted)
			<-releaseThird
			return []remote.SearchEntry{{Path: "fresh/" + query + ".txt", Size: 2, MTimeNS: 20}}, nil
		default:
			return nil, errors.New("unexpected concurrent server search")
		}
	}
	setQuery := func(q string) {
		c.searchEntry.SetText(q)
		if c.searchTimer != nil {
			c.searchTimer.Stop()
		}
		c.runSearch()
	}

	setQuery("first")
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first server search did not start")
	}
	setQuery("second")
	setQuery("third")
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	if len(calls) != 1 {
		got := append([]string(nil), calls...)
		mu.Unlock()
		t.Fatalf("server searches while one is in flight = %v", got)
	}
	mu.Unlock()

	close(releaseFirst)
	select {
	case <-thirdStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("latest queued server search did not start")
	}
	select {
	case <-applied:
	case <-time.After(2 * time.Second):
		t.Fatal("first result was not dispatched")
	}
	if len(c.searchHits) != 0 {
		t.Fatalf("stale server result replaced current results: %+v", c.searchHits)
	}

	close(releaseThird)
	select {
	case <-applied:
	case <-time.After(2 * time.Second):
		t.Fatal("latest result was not dispatched")
	}
	mu.Lock()
	gotCalls := append([]string(nil), calls...)
	gotMax := maxActive
	mu.Unlock()
	if !reflect.DeepEqual(gotCalls, []string{"first", "third"}) {
		t.Fatalf("server calls = %v, want [first third]", gotCalls)
	}
	if gotMax != 1 {
		t.Fatalf("max concurrent server searches = %d, want 1", gotMax)
	}
	if len(c.searchHits) != 1 || c.searchHits[0].Path != "fresh/third.txt" {
		t.Fatalf("final search hits = %+v", c.searchHits)
	}
}

func TestRunSearchClearsQueuedServerSearchWhenQueryCleared(t *testing.T) {
	c := newTestClient(t)
	c.searchIdx.entries = map[string]state.EntryState{
		"locale.txt": {Digest: "a", Size: 1, MTimeNS: 10},
	}
	c.searchIdx.at = time.Now()

	oldDisable := disableBackgroundLoads
	disableBackgroundLoads = false
	t.Cleanup(func() {
		if c.searchTimer != nil {
			c.searchTimer.Stop()
		}
		disableBackgroundLoads = oldDisable
	})
	oldSearch := searchClientSearch
	t.Cleanup(func() { searchClientSearch = oldSearch })
	oldDispatch := searchDispatch
	applied := make(chan struct{}, 4)
	searchDispatch = func(fn func()) {
		fn()
		applied <- struct{}{}
	}
	t.Cleanup(func() { searchDispatch = oldDispatch })

	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	calls := []string{}
	searchClientSearch = func(_ *remote.Client, query string, _ int) ([]remote.SearchEntry, error) {
		mu.Lock()
		calls = append(calls, query)
		callIndex := len(calls)
		mu.Unlock()
		if callIndex == 1 {
			close(started)
		}
		<-release
		return nil, nil
	}
	setQuery := func(q string) {
		c.searchEntry.SetText(q)
		if c.searchTimer != nil {
			c.searchTimer.Stop()
		}
		c.runSearch()
	}
	setQuery("first")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first server search did not start")
	}
	setQuery("queued")
	setQuery("")
	close(release)
	select {
	case <-applied:
	case <-time.After(2 * time.Second):
		t.Fatal("server result not dispatched")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		c.searchIdx.serverMu.Lock()
		busy := c.searchIdx.serverBusy
		pending := c.searchIdx.serverPending
		c.searchIdx.serverMu.Unlock()
		if !busy && pending == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server search state not cleared: busy=%v pending=%v", busy, pending)
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	got := append([]string(nil), calls...)
	mu.Unlock()
	if !reflect.DeepEqual(got, []string{"first"}) {
		t.Fatalf("queued search was not cancelled: calls = %v", got)
	}
}
