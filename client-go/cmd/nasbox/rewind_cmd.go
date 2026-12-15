package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"nasbox-go/internal/config"
	"nasbox-go/internal/remote"
	"nasbox-go/internal/state"
)

// rewindRelativePath normalizes a --path value to a slash-separated path
// relative to the local root: absolute paths are converted with
// relativeToRoot (an error when outside the root), relative paths are kept
// (separators normalized, cleaned).
func rewindRelativePath(root, p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if filepath.IsAbs(p) {
		if root != "" && canonicalDir(p) == canonicalDir(root) {
			return ".", nil
		}
		relative, err := relativeToRoot(root, p)
		if err != nil {
			return "", err
		}
		return relative, nil
	}
	return filepath.ToSlash(filepath.Clean(p)), nil
}

// rewindOptions is the parsed command line of `nasbox-go rewind`.
type rewindOptions struct {
	// To is the target date/time (from --to or from the positional date).
	To string
	// Paths are the raw --path values plus any extra positional paths.
	Paths []string
	// Execute applies the rewind instead of only previewing/opening the dialog.
	Execute bool
}

// splitRewindOption recognizes --name / -name and --name=value / -name=value.
// name is empty for anything that is not one of our known options.
func splitRewindOption(arg string) (name, value string, hasValue bool, ok bool) {
	for _, candidate := range []string{"to", "path", "execute"} {
		for _, prefix := range []string{"--" + candidate, "-" + candidate} {
			if arg == prefix {
				return candidate, "", false, true
			}
			if strings.HasPrefix(arg, prefix+"=") {
				return candidate, strings.TrimPrefix(arg, prefix+"="), true, true
			}
		}
	}
	return "", "", false, false
}

// parseRewindArgs parses rewind flags manually: flag.FlagSet stops at the
// first positional argument, which used to silently drop a trailing --path or
// --execute (turning a scoped rewind into a whole-tree execution).
//
// Flags may appear anywhere, before or after the positional date. Multiple
// positional paths are supported for file-manager launches (`--path %F`, where
// %F expands to several absolute paths). For compatibility with existing
// installations a non-absolute positional argument next to --path remains the
// date (e.g. `rewind --path docs/a 2026-12-01`). When --to is already given,
// trailing positionals are extra paths. Unknown options and stray arguments
// starting with "-" are rejected instead of being ignored.
func parseRewindArgs(args []string) (rewindOptions, error) {
	opts := rewindOptions{}
	positional := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, hasValue, ok := splitRewindOption(arg)
		if !ok {
			if strings.HasPrefix(arg, "-") {
				return opts, fmt.Errorf("rewind: opzione sconosciuta %q", arg)
			}
			positional = append(positional, arg)
			continue
		}
		switch name {
		case "to":
			if !hasValue {
				if i+1 >= len(args) {
					return opts, fmt.Errorf("rewind: --to richiede un valore")
				}
				i++
				value = args[i]
			}
			if value == "" {
				return opts, fmt.Errorf("rewind: --to richiede un valore")
			}
			opts.To = value
		case "path":
			if !hasValue {
				if i+1 >= len(args) {
					return opts, fmt.Errorf("rewind: --path richiede un valore")
				}
				i++
				value = args[i]
			}
			if value == "" {
				return opts, fmt.Errorf("rewind: --path richiede un valore")
			}
			opts.Paths = append(opts.Paths, value)
		case "execute":
			if hasValue {
				parsed, err := strconv.ParseBool(value)
				if err != nil {
					return opts, fmt.Errorf("rewind: --execute non valido %q", value)
				}
				opts.Execute = parsed
			} else {
				opts.Execute = true
			}
		}
	}
	switch {
	case len(opts.Paths) > 0 && len(positional) > 0 && filepath.IsAbs(positional[0]):
		// File-manager menus expand %F into several absolute paths after
		// --path; all of them are paths (the first valid one gets the action).
		opts.Paths = append(opts.Paths, positional...)
	case opts.To != "":
		// --to already supplied: any positional argument can only be an
		// extra path, never a date. Without --path there is nothing sensible
		// to do with it, so reject it rather than silently dropping it.
		if len(positional) > 0 {
			if len(opts.Paths) == 0 {
				return opts, fmt.Errorf("rewind: argomenti in eccesso: %s", strings.Join(positional, " "))
			}
			opts.Paths = append(opts.Paths, positional...)
		}
	case len(opts.Paths) > 0 && len(positional) > 0:
		// No date flag yet and --path given: a non-absolute positional is the
		// legacy date argument (`rewind --path P 2026-12-01`).
		if len(positional) > 1 {
			return opts, fmt.Errorf("rewind: argomenti in eccesso: %s", strings.Join(positional, " "))
		}
		if positional[0] == "" {
			return opts, fmt.Errorf("rewind: data mancante")
		}
		opts.To = positional[0]
	case len(positional) > 0:
		if len(positional) > 1 {
			return opts, fmt.Errorf("rewind: argomenti in eccesso: %s", strings.Join(positional, " "))
		}
		if positional[0] == "" {
			return opts, fmt.Errorf("rewind: data mancante")
		}
		opts.To = positional[0]
	}
	if opts.To == "" && len(opts.Paths) == 0 {
		return opts, fmt.Errorf("rewind: specifica una data (--to <data>) o un percorso (--path <percorso>)")
	}
	if opts.Execute && opts.To == "" {
		return opts, fmt.Errorf("rewind: --execute richiede una data (--to <data>)")
	}
	return opts, nil
}

// rewindTargetIsRoot reports whether a raw --path argument points at the
// NASBox root itself. Scoped rewind refuses the root: whole-tree rewind is
// expressed without --path.
func rewindTargetIsRoot(cfg *config.Config, raw string) bool {
	if raw == "" {
		return false
	}
	if filepath.IsAbs(raw) {
		for _, root := range actionRoots(cfg) {
			if canonicalDir(raw) == canonicalDir(root) {
				return true
			}
		}
		return false
	}
	return filepath.ToSlash(filepath.Clean(filepath.FromSlash(raw))) == "."
}

// sameRewindConfigPath compares two config paths canonically so `./client.json`
// and its absolute/symlinked spelling are treated as the same file.
func sameRewindConfigPath(a, b string) bool {
	if a == "" || b == "" {
		return a == "" && b == ""
	}
	absA, err := filepath.Abs(a)
	if err != nil {
		absA = filepath.Clean(a)
	}
	absB, err := filepath.Abs(b)
	if err != nil {
		absB = filepath.Clean(b)
	}
	if resolved, err := filepath.EvalSymlinks(absA); err == nil {
		absA = resolved
	}
	if resolved, err := filepath.EvalSymlinks(absB); err == nil {
		absB = resolved
	}
	return absA == absB
}

// rewindIPCAllowed reports whether it is safe to send a rewind dialog request
// to the running GUI. The GUI control socket is global, not per-config: with
// an explicit --config different from the default one, an IPC call would reach
// a GUI bound to another configuration/repository and act on the wrong tree.
func rewindIPCAllowed(cfgPath, defaultPath string) bool {
	if cfgPath == "" {
		return true
	}
	if defaultPath == "" {
		return false
	}
	return sameRewindConfigPath(cfgPath, defaultPath)
}

// rewindSendDialogAction routes a path-only rewind request to the GUI, or
// fails clearly when an explicit non-default --config was supplied.
func rewindSendDialogAction(cfgPath, argument string) error {
	if !rewindIPCAllowed(cfgPath, config.DefaultPath()) {
		return fmt.Errorf("configurazione personalizzata %s: non invio l'azione a una GUI avviata con un'altra configurazione; riapri la GUI con lo stesso --config oppure usa --to <data> [--execute] da riga di comando", cfgPath)
	}
	return sendActionOrStart("rewind", argument)
}

func rewindPathError(raw string) string {
	return fmt.Sprintf("%s: riavvolgi l'intero albero dallo storico / senza --path", raw)
}

// rewindCmd: anteprima (default, sola lettura) o esecuzione (--execute)
// del ripristino dell'albero NAS allo stato a una data passata.
func rewindCmd(args []string) {
	cfgPath, rest := splitConfigFlag(args)
	opts, err := parseRewindArgs(rest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	cfg, err := loadConfigFrom(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	rawPaths := opts.Paths
	multiPath := len(rawPaths) > 0 && opts.To == "" && !opts.Execute
	rewindPath := ""
	if len(rawPaths) > 0 {
		filtered := make([]string, 0, len(rawPaths))
		failures := []string{}
		for _, raw := range rawPaths {
			if rewindTargetIsRoot(cfg, raw) {
				failures = append(failures, rewindPathError(raw))
				continue
			}
			filtered = append(filtered, raw)
		}
		valid, pathFailures := parseActionPaths(cfg, filtered, false)
		failures = append(failures, pathFailures...)
		if len(valid) == 0 {
			notifyActionErrors("rewind", failures)
			os.Exit(2)
		}
		if multiPath {
			if err := rewindSendDialogAction(cfgPath, valid[0]); err != nil {
				failures = append(failures, err.Error())
			}
			if len(failures) > 0 {
				notifyActionErrors("rewind", failures)
				os.Exit(1)
			}
			return
		}
		if len(failures) > 0 {
			notifyActionErrors("rewind", failures)
			os.Exit(2)
		}
		if len(valid) > 1 {
			notifyActionErrors("rewind", []string{"seleziona un solo percorso con --to/--execute"})
			os.Exit(2)
		}
		rewindPath = valid[0]
	}
	dateValue := opts.To
	if dateValue == "" && len(opts.Paths) > 0 {
		// No date given: open the per-path rewind dialog in the GUI
		// (starts it if needed) — the file-manager integration point.
		if err := rewindSendDialogAction(cfgPath, rewindPath); err != nil {
			notifyActionError("rewind", err.Error())
			os.Exit(1)
		}
		return
	}
	if dateValue == "" {
		fmt.Fprintln(os.Stderr, "uso: nasbox rewind --to <data> [--path <percorso>] [--execute]  |  nasbox rewind --path <percorso>")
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
	plan, err := client.RewindPlan(when.Unix(), rewindPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if rewindPath != "" && rewindPath != "." && plan.Path != rewindPath {
		fmt.Fprintf(os.Stderr, "il demone NAS non ha confermato il filtro percorso del rewind (atteso %q, ricevuto %q): aggiorna il demone\n", rewindPath, plan.Path)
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
	if !opts.Execute {
		fmt.Println("Anteprima: nessuna modifica. Aggiungi --execute per applicare.")
		return
	}
	store, err := state.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer store.Close()
	result, err := client.RewindExecute(when.Unix(), store.DeviceID(), rewindPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rewind non completato:", err)
		os.Exit(1)
	}
	fmt.Printf("Rewind applicato: %d ripristinati, %d eliminati, %d non disponibili, %d errori\n",
		result.Restored, result.Deleted, result.Unavailable, result.Failed)
}
