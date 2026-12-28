// Experiment only: does a fault that fmt catches end a program on this
// processor? With arguments: how much of the stack is left, and how often.
package main

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"sync"
)

//go:noinline
func deep(n int, u *url.URL) (int, string) {
	var b [64]byte
	b[n%64] = 1
	if n == 0 {
		return 0, fmt.Sprintf("using cached proxy %v", u)
	}
	x, s := deep(n-1, u)
	return x + int(b[n%64]), s
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "once" { // as in the log of the test
		done := make(chan string)
		go func() { done <- fmt.Sprintf("using cached proxy %v", (*url.URL)(nil)) }()
		fmt.Println(<-done)
		return
	}
	n, _ := strconv.Atoi(os.Args[1])
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() { deep(n, nil) })
	}
	wg.Wait()
	fmt.Println("ok")
}
