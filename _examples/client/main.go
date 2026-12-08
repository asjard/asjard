package main

import (
	"io"
	"log"
	"net/http"
	"time"
)

func main() {
	client := &http.Client{
		Timeout: 6 * time.Millisecond,
	}
	resp, err := client.Get("http://192.168.1.172:8101/api/v1/docs/users/?name=abc123")
	if err != nil {
		log.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Fatal(err)
	}
	log.Println(string(b))
}
