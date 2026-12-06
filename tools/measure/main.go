package main

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"time"
)

func main() {
	base := "http://localhost:5080"
	if len(os.Args) > 1 {
		base = os.Args[1]
	}
	url := base + "/rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14"
	client := &http.Client{Timeout: 5 * time.Second}
	const n = 1000
	durations := make([]time.Duration, n)
	var total time.Duration
	for i := 0; i < n; i++ {
		start := time.Now()
		resp, err := client.Get(url)
		if err != nil {
			panic(err)
		}
		_ = resp.Body.Close()
		d := time.Since(start)
		durations[i] = d
		total += d
	}
	slices.Sort(durations)
	avg := total / n
	p95 := durations[int(float64(n)*0.95)]
	fmt.Printf("1000 searches: avg=%v p95=%v\n", avg, p95)
}
