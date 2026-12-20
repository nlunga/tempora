// Command ssehold opens and holds many live-update streams
// (GET /api/v1/events) to measure what open browser tabs cost.
//
// Each stream presents a mailbox cookie from a seed file written by
// smtpload. Every real browser has its own address, and the API limits
// streams per address, so each stream sends its own X-Forwarded-For
// address from 198.18.0.0/15 (reserved for benchmarking). The API only
// honours that header from a trusted proxy, so run this inside the Docker
// network against the API directly, as the web proxy would:
//
//	ssehold -url http://api:8080 -seed seed.json -streams 2000 -hold 60s
//
// It prints a JSON summary: streams opened, refused (429), failed, and the
// events received while holding.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type seed struct {
	Cookie string `json:"cookie"`
}

type report struct {
	Streams       int     `json:"streams"`
	Opened        int64   `json:"opened"`
	Refused       int64   `json:"refused_429"`
	Failed        int64   `json:"failed"`
	DroppedEarly  int64   `json:"dropped_before_end"`
	Events        int64   `json:"events"`
	OpenSeconds   float64 `json:"open_seconds"`
	HoldSeconds   float64 `json:"hold_seconds"`
	FirstFailure  string  `json:"first_failure,omitempty"`
	SourceAddress string  `json:"source_addresses"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ssehold:", err)
		os.Exit(1)
	}
}

func run() error {
	base := flag.String("url", "http://api:8080", "API base URL")
	seedPath := flag.String("seed", "seed.json", "seed file written by smtpload -seed")
	n := flag.Int("streams", 1000, "streams to open")
	hold := flag.Duration("hold", time.Minute, "how long to hold the streams once opened")
	rate := flag.Int("rate", 200, "streams opened per second")
	flag.Parse()
	if *n < 1 || *n > 130000 {
		return fmt.Errorf("-streams must be 1..130000")
	}

	raw, err := os.ReadFile(*seedPath)
	if err != nil {
		return err
	}
	var seeds []seed
	if err := json.Unmarshal(raw, &seeds); err != nil {
		return err
	}
	if len(seeds) == 0 {
		return fmt.Errorf("seed file has no mailboxes")
	}

	rep := report{Streams: *n, SourceAddress: "198.18.0.0/15, one per stream"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: -1, DisableCompression: true}}
	var firstErr sync.Once
	fail := func(msg string) {
		atomic.AddInt64(&rep.Failed, 1)
		firstErr.Do(func() { rep.FirstFailure = msg })
	}

	var wg sync.WaitGroup
	var holding sync.WaitGroup // released once every stream had its chance to open
	holding.Add(*n)
	var ending atomic.Bool
	start := time.Now()
	tick := time.NewTicker(time.Second / time.Duration(*rate))
	defer tick.Stop()
	for i := 0; i < *n; i++ {
		<-tick.C
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			opened := false
			defer func() {
				if !opened {
					holding.Done()
				}
			}()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, *base+"/api/v1/events", nil)
			req.Header.Set("Cookie", seeds[i%len(seeds)].Cookie)
			req.Header.Set("Accept", "text/event-stream")
			req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.%d.%d.%d", 18+i>>16&1, i>>8&255, i&255))
			res, err := client.Do(req)
			if err != nil {
				fail(err.Error())
				return
			}
			defer func() { _ = res.Body.Close() }()
			switch res.StatusCode {
			case http.StatusOK:
			case http.StatusTooManyRequests:
				atomic.AddInt64(&rep.Refused, 1)
				return
			default:
				fail(fmt.Sprintf("status %d", res.StatusCode))
				return
			}
			opened = true
			atomic.AddInt64(&rep.Opened, 1)
			holding.Done()
			sc := bufio.NewScanner(res.Body)
			for sc.Scan() {
				if line := sc.Text(); strings.HasPrefix(line, "event: ") && line != "event: ready" {
					atomic.AddInt64(&rep.Events, 1)
				}
			}
			if !ending.Load() {
				atomic.AddInt64(&rep.DroppedEarly, 1)
			}
		}(i)
	}
	holding.Wait()
	rep.OpenSeconds = time.Since(start).Seconds()
	fmt.Fprintf(os.Stderr, "ssehold: %d open, %d refused, %d failed; holding %s\n", rep.Opened, rep.Refused, rep.Failed, *hold)
	time.Sleep(*hold)
	rep.HoldSeconds = hold.Seconds()
	ending.Store(true)
	cancel()
	wg.Wait()

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}
