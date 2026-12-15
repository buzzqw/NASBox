// Command nasbox-server is the production NAS daemon: the in-house Go
// replacement for the legacy bash server script (kept in the repo for
// compatibility only, not installed). It speaks the same wire protocol so
// older clients keep working.
package main

import (
	"fmt"
	"os"

	"nasbox-go/internal/serverd"
)

func main() {
	serverd.LoadVersion()
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	opts, rest, err := serverd.ParseOptions(args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return serverd.Usage()
	}
	ctx, err := serverd.Open(opts)
	if err != nil {
		return err
	}
	defer ctx.Close()
	return serverd.Dispatch(ctx, rest[0], rest[1:])
}
