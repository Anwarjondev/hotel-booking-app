package main

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"time"
)

func main() {
	base := "http://localhost:5080"
	if len(os.Args) > 1 {
		base = os.Args[1]
	}
	client := &http.Client{Timeout: 5 * time.Second}
	rooms := []string{"R7", "R8"}
	okCount := 0
	for i := 0; i < 30; i++ {
		room := rooms[i%2]
		day := (i / 2) + 1
		body := fmt.Sprintf(`{"room":"%s","checkIn":"2026-12-%02d","checkOut":"2026-12-%02d","guestName":"Guest%d","guestEmail":"g%d@example.com"}`, room, day, day+1, i, i)
		resp, err := client.Post(base+"/reservations", "application/json", bytes.NewBufferString(body))
		if err != nil {
			fmt.Printf("booking %d err: %v\n", i, err)
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusCreated {
			okCount++
		}
	}
	fmt.Printf("burst complete: %d/30 created\n", okCount)
}
