//go:build resilience

package fault

import (
	"os"
	"strings"
	"sync"
	"time"
)

var mu sync.Mutex

func armed() string { b, _ := os.ReadFile("/probe/arm"); return strings.TrimSpace(string(b)) }

// The coordinator removes the arm file before restarting the killed process.
func Point(name string) {
	key := armed()
	if key != name && key != "panic:"+name {
		return
	}
	if err := os.WriteFile("/probe/hit", []byte(name), 0600); err != nil {
		panic(err)
	}
	for armed() == key {
		time.Sleep(10 * time.Millisecond)
	}
	if key != name {
		panic("synthetic component panic")
	}
}
func Sent(key string) bool {
	mu.Lock()
	defer mu.Unlock()
	f, err := os.OpenFile("/probe/calls", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		panic(err)
	}
	if _, err = f.WriteString(key + "\n"); err != nil {
		panic(err)
	}
	if err = f.Close(); err != nil {
		panic(err)
	}
	return armed() == "retry"
}
