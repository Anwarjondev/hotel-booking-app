package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

func main() {
	base := "http://localhost:5080"
	if len(os.Args) > 1 {
		base = os.Args[1]
	}
	client := &http.Client{Timeout: 10 * time.Second}
	bodies := []string{
		`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`,
		`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Omar","guestEmail":"omar@example.com"}`,
	}
	var wg sync.WaitGroup
	wg.Add(2)
	for i, b := range bodies {
		go func(idx int, payload string) {
			defer wg.Done()
			resp, err := client.Post(base+"/reservations", "application/json", bytes.NewBufferString(payload))
			if err != nil {
				fmt.Printf("req %d error: %v\n", idx, err)
				return
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			fmt.Printf("req %d -> %d %s\n", idx, resp.StatusCode, string(raw))
		}(i, b)
	}
	wg.Wait()
}
