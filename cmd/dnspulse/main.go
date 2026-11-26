package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"dnspulse/internal/pulse"
)

func main() {
	if len(os.Args) != 2 || os.Args[1] != "demo" {
		fmt.Fprintln(os.Stderr, "usage: dnspulse demo")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := pulse.Demo(ctx, os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dnspulse:", err)
		os.Exit(1)
	}
}
