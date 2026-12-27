package cmd

import (
	"sync"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// slots limits how many installs and updates run at the same time, whichever
// part of a batch they're from.
var slots = make(chan struct{}, 4)

func limited(f func()) {
	slots <- struct{}{}
	defer func() { <-slots }()
	f()
}

// oneByOne has the installers whose tools can't run next to each other: custom
// scripts share the terminal, and npm and gem write to one folder each.
var oneByOne = map[string]bool{"custom": true, "npm": true, "gem": true}

// inBatches runs do for every tool, several at a time if parallel is set.
func inBatches(tools []registry.Tool, parallel bool, do func(i int)) {
	if !parallel {
		for i := range tools {
			do(i)
		}
		return
	}
	queues := map[string][]int{}
	var wg sync.WaitGroup
	start := func(queue ...int) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, i := range queue {
				limited(func() { do(i) })
			}
		}()
	}
	for i, t := range tools {
		if oneByOne[t.Installer] {
			queues[t.Installer] = append(queues[t.Installer], i)
		} else {
			start(i)
		}
	}
	for _, q := range queues {
		start(q...)
	}
	wg.Wait()
}
