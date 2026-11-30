package remote

import "testing"

func TestNewestServerUpdateOnlyNewerInSameDir(t *testing.T) {
	listing := "/srv/a/sync-daemon-server-3.25.0.sh\n/srv/a/sync-daemon-server-3.27.1.sh\n" +
		"/srv/a/sync-daemon-server-3.27.0.sh\n/srv/b/sync-daemon-server-9.0.0.sh\n/srv/a/sync-daemon-server-x.sh\n"
	update := newestServerUpdate(listing, "/srv/a", "3.26.0")
	if update == nil || update.Version != "3.27.1" || update.Path != "/srv/a/sync-daemon-server-3.27.1.sh" {
		t.Fatalf("update = %+v", update)
	}
	if newestServerUpdate(listing, "/srv/a", "3.27.1") != nil {
		t.Fatal("no update must be offered when already current")
	}
}

func TestParseGoServerUpdateAvailability(t *testing.T) {
	update := parseGoServerUpdate("Aggiornamento server disponibile: 3.40.0\n", "3.39.6")
	if update == nil || !update.Native || update.Version != "3.40.0" {
		t.Fatalf("update Go non rilevato: %+v", update)
	}
	if update := parseGoServerUpdate("Nessun aggiornamento server disponibile.\n", "3.39.6"); update != nil {
		t.Fatalf("nessun aggiornamento interpretrato come disponibile: %+v", update)
	}
	if update := parseGoServerUpdate("Aggiornamento server disponibile: 3.39.6\n", "3.39.6"); update != nil {
		t.Fatalf("versione corrente proposta come aggiornamento: %+v", update)
	}
}

func TestParseKeyValues(t *testing.T) {
	values := parseKeyValues("VERSION=3.27.0\nRUNNING=true\nnoise\n")
	if values["VERSION"] != "3.27.0" || values["RUNNING"] != "true" {
		t.Fatalf("%v", values)
	}
}
