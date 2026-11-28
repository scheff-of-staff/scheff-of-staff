// Command stub-model stands in for the model gateway (LiteLLM) in the
// demo. It speaks the same OpenAI-style API, answers from the request
// alone, and makes no outbound calls, so the demo needs no API key.
//
// Configuration (environment only):
//
//	STUB_KEY     bearer token callers must send (required)
//	STUB_LISTEN  listen address (default ":4000", LiteLLM's port)
//
// `stub-model -healthcheck` asks the running server for /healthz and
// exits 0 or 1; the image has no shell, so this is its health check.
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	health := flag.Bool("healthcheck", false, "check a running server's /healthz and exit")
	flag.Parse()

	addr := os.Getenv("STUB_LISTEN")
	if addr == "" {
		addr = ":4000"
	}
	if *health {
		os.Exit(healthcheck(addr))
	}
	key := os.Getenv("STUB_KEY")
	if key == "" {
		log.Fatal("STUB_KEY is required: the bearer token callers send")
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           newServer(key),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	log.Printf("demo stub model listening on %s", addr)
	log.Fatal(srv.ListenAndServe())
}

func healthcheck(addr string) int {
	host := addr
	if len(host) > 0 && host[0] == ':' {
		host = "127.0.0.1" + host
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + host + "/healthz")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
