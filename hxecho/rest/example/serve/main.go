// Command serve boots the rest demo behind the kit sandbox harness.
// It prints the base URL and blocks until interrupted.
//
//	serve -seed full   # boot with the seeded notes (default: empty)
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/joyboydata/kit/hxecho/rest/example/demo"
	sandbox "github.com/joyboydata/kit/sandbox"
)

func main() {
	seed := flag.String("seed", "empty", "seed scenario to boot with (empty, full)")
	flag.Parse()

	store := demo.NewMemStore()
	mount, seeds := demo.Build(store)
	env, err := sandbox.Start(sandbox.Config{
		Source: sandbox.Static{
			Mount: mount,
			Seeds: seeds,
			Describe: func() any {
				return map[string]int{"notes": len(store.List())}
			},
		},
		Default: *seed,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "sandbox:", err)
		os.Exit(1)
	}
	defer env.Close()
	fmt.Println(env.BaseURL)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
}
