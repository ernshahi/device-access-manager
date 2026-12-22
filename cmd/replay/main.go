// Command replay plays a recorded session in the terminal.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"device-access-manager/internal/recording"
)

func main() {
	pause := flag.Duration("max-pause", 2*time.Second, "longest pause to keep; 0 prints everything at once")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: replay [-max-pause 2s] FILE")
		os.Exit(2)
	}
	f, err := os.Open(flag.Arg(0))
	if err == nil {
		defer f.Close()
		err = recording.Replay(f, os.Stdout, *pause)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "replay:", err)
		os.Exit(1)
	}
	fmt.Println()
}
