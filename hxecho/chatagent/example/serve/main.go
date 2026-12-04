// Command serve boots the chatagent demo behind the kit sandbox harness.
// It prints the base URL and blocks until interrupted.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/joyboydata/kit/hxecho/chatagent/example/demo"
	sandbox "github.com/joyboydata/kit/sandbox"
)

func main() {
	d, err := demo.New()
	if err != nil {
		fmt.Fprintln(os.Stderr, "demo:", err)
		os.Exit(1)
	}
	env, err := sandbox.Start(d.Mount,
		sandbox.WithSeeds(d.Seeds, ""),
		sandbox.WithDumpStateFn(func() any {
			n, derr := d.MessageCount(context.Background(), "t1")
			if derr != nil {
				return map[string]string{"t1": derr.Error()}
			}
			return map[string]int{"t1": n}
		}))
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
