package engine

import "testing"

// TestClassifyFailure pins the split between normal contention/transient
// network trouble and real faults: the point of the change is that a held NAS
// lease or a timeout must stop being logged as ERROR.
func TestClassifyFailure(t *testing.T) {
	cases := []struct {
		message         string
		busy, transient bool
	}{
		{"lease NAS non acquisito: in coda", true, false},
		{"lease NAS occupato da un altro PC: riprovo più tardi", true, false},
		{"sync-daemon: lock occupato", true, false},
		{"ssh: exit status 255: ssh: connect to host 192.168.1.119 port 22: Connection timed out", false, true},
		{"ssh: exit status 255: Connection timed out during banner exchange", false, true},
		{"write: connection reset by peer", false, true},
		{"manifest invariato (rev 28128): export completo limitato dal guard", false, true},
		{"staging-publish: destinazione gia' esistente e non equivalente", false, false},
	}
	for _, test := range cases {
		busy, transient := classifyFailure(test.message)
		if busy != test.busy || transient != test.transient {
			t.Errorf("%q: busy=%v transient=%v, want %v/%v", test.message, busy, transient, test.busy, test.transient)
		}
	}
}
