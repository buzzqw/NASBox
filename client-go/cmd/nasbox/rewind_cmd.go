package main

import (
	"flag"
	"fmt"
	"os"

	"nasbox-go/internal/remote"
	"nasbox-go/internal/state"
)

// rewindCmd: anteprima (default, sola lettura) o esecuzione (--execute)
// del ripristino dell'albero NAS allo stato a una data passata.
func rewindCmd(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	flags := flag.NewFlagSet("rewind", flag.ContinueOnError)
	toFlag := flags.String("to", "", "data/ora obiettivo (es. \"2026-12-01 15:04\", RFC3339 o unix)")
	executeFlag := flags.Bool("execute", false, "applica davvero (default: solo anteprima)")
	if err := flags.Parse(rest); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	dateValue := *toFlag
	if dateValue == "" && len(flags.Args()) > 0 {
		dateValue = flags.Arg(0)
	}
	if dateValue == "" {
		fmt.Fprintln(os.Stderr, "uso: nasbox rewind --to <data> [--execute]")
		os.Exit(2)
	}
	when, err := remote.ParseRewindTime(dateValue)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := startupUpdateRecovery(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := bootstrapConfig(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "bootstrap NAS fallito:", err)
		os.Exit(1)
	}
	client := remote.New(cfg)
	plan, err := client.RewindPlan(when.Unix())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Rewind a %s: %d file da ripristinare, %d da eliminare, %d non disponibili (chunk mancanti)\n",
		when.Format("2006-01-02 15:04:05"), len(plan.Restores), len(plan.Deletes), len(plan.Unavailable))
	fmt.Printf("(journal: %d/%d commit conservati nel bersaglio)\n", plan.KeepCommits, plan.TotalCommits)
	shown := 0
	for _, op := range plan.Restores {
		if shown >= 50 {
			break
		}
		fmt.Printf("  ripristina: %s (%d byte)\n", op.Path, op.Size)
		shown++
	}
	for _, p := range plan.Deletes {
		if shown >= 50 {
			break
		}
		fmt.Printf("  elimina: %s\n", p)
		shown++
	}
	for _, p := range plan.Unavailable {
		if shown >= 50 {
			break
		}
		fmt.Printf("  non disponibile: %s\n", p)
		shown++
	}
	if shown < len(plan.Restores)+len(plan.Deletes)+len(plan.Unavailable) {
		fmt.Println("  ... (elenco troncato)")
	}
	if !*executeFlag {
		fmt.Println("Anteprima: nessuna modifica. Aggiungi --execute per applicare.")
		return
	}
	store, err := state.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	result, err := client.RewindExecute(when.Unix(), store.DeviceID())
	if err != nil {
		fmt.Fprintln(os.Stderr, "rewind non completato:", err)
		os.Exit(1)
	}
	fmt.Printf("Rewind applicato: %d ripristinati, %d eliminati, %d non disponibili, %d errori\n",
		result.Restored, result.Deleted, result.Unavailable, result.Failed)
}
