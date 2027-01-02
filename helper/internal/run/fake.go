package run

import (
	"context"
	"slices"
	"sync"
)

// Fake is a Runner for tests: it answers from a list and notes every call.
type Fake struct {
	mu    sync.Mutex
	Calls [][]string
	Cmds  []Cmd
	rules []rule
}

type rule struct {
	prefix []string
	answer func(Cmd) Result
}

// On sets the answer for calls that start with these words. The longest match
// counts, and among equals the one set last.
func (f *Fake) On(argvPrefix []string, r Result) {
	f.Do(argvPrefix, func(Cmd) Result { return r })
}

// Do is On with an answer worked out at the call.
func (f *Fake) Do(argvPrefix []string, answer func(Cmd) Result) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rules = append(f.rules, rule{argvPrefix, answer})
}

// Seen returns the calls that start with these words.
func (f *Fake) Seen(argvPrefix ...string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.Calls {
		if hasPrefix(c, argvPrefix) {
			out = append(out, c)
		}
	}
	return out
}

func hasPrefix(argv, prefix []string) bool {
	return len(argv) >= len(prefix) && slices.Equal(argv[:len(prefix)], prefix)
}

// Run answers a call; one that nothing was set for ends with status 127.
func (f *Fake) Run(_ context.Context, c Cmd) (Result, error) {
	f.mu.Lock()
	f.Calls = append(f.Calls, slices.Clone(c.Argv))
	f.Cmds = append(f.Cmds, c)
	best := -1
	for i, r := range f.rules {
		if hasPrefix(c.Argv, r.prefix) && (best < 0 || len(r.prefix) >= len(f.rules[best].prefix)) {
			best = i
		}
	}
	var answer func(Cmd) Result
	if best >= 0 {
		answer = f.rules[best].answer
	}
	f.mu.Unlock()
	if answer == nil {
		return Result{Exit: 127}, nil
	}
	return answer(c), nil
}
