package main

import (
	"context"
	"fmt"
	"os"

	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/core"
)

func main() {
	ag, err := synth.NewAgent("size-check", "minimal", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = ag
	_ = context.Background()
}
