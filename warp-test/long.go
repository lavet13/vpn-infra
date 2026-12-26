package main

import (
	"fmt"
	"sync"
	"time"
)

const (
	maxSilence = 5 * time.Second  // a longer pause is noticed by a person
	deadAfter  = 20 * time.Second // after such a pause the connection counts as dead
)

// watch pings one side of the path again and again and remembers how it went.
type watch struct {
	mu      sync.Mutex
	pings   pings
	last    time.Time     // the last answer
	silence time.Duration // the longest pause between answers
}

func newWatch() *watch { return &watch{last: time.Now()} }

func (w *watch) run(ping func() (time.Duration, bool), every time.Duration, stop <-chan struct{}) {
	for {
		took, ok := ping()
		w.mu.Lock()
		w.pings.sent++
		if ok {
			w.pings.got++
			w.pings.total += took
			w.silence = max(w.silence, time.Since(w.last))
			w.last = time.Now()
		}
		w.mu.Unlock()
		select {
		case <-stop:
			return
		case <-time.After(every):
		}
	}
}

// quiet tells for how long there has been no answer.
func (w *watch) quiet() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return time.Since(w.last)
}

type longResult struct {
	endpoint string
	limit    time.Duration
	lasted   time.Duration
	loss     int
	silence  time.Duration
	warpLive bool // when the connection died, WARP itself still answered
}

func (r longResult) died() bool { return r.lasted < r.limit }

func (r longResult) good() bool {
	return !r.died() && r.loss <= maxLoss && r.silence <= maxSilence
}

func (r longResult) String() string {
	lasted := fmt.Sprintf("%d:%02d", int(r.lasted.Minutes()), int(r.lasted.Seconds())%60)
	line := fmt.Sprintf("%-22s  ", r.endpoint)
	switch {
	case r.died() && r.warpLive:
		return line + "оборвался через " + lasted + ": WARP отвечает, сервер нет"
	case r.died():
		return line + "оборвался через " + lasted + ": WARP не отвечает"
	}
	line += fmt.Sprintf("%s  потери %d%%, самая долгая пауза %.1f с", lasted, r.loss, r.silence.Seconds())
	switch {
	case r.loss > maxLoss:
		return line + fmt.Sprintf("  не подходит: потери больше %d%%", maxLoss)
	case r.silence > maxSilence:
		return line + fmt.Sprintf("  не подходит: пауза дольше %.0f с", maxSilence.Seconds())
	}
	return line + "  OK"
}

// testLong keeps one connection open for limit. A short test misses the usual trouble:
// the connection starts well, and dies when WireGuard renews its keys every two
// minutes, or when the network decides that it does not like it.
func testLong(e entry, server *config, limit time.Duration) longResult {
	r := longResult{endpoint: e.endpoint, limit: limit}
	p, ok := connect(e, server)
	defer p.stop()
	if !ok {
		r.warpLive = p.inner != nil
		return r
	}

	start := time.Now()
	stop := make(chan struct{})
	toWarp, toServer := newWatch(), newWatch()
	var done sync.WaitGroup
	done.Go(func() {
		toWarp.run(func() (time.Duration, bool) {
			return p.outer.pingOnce(warpDNS, 100, 1500*time.Millisecond)
		}, time.Second, stop)
	})
	done.Go(func() {
		toServer.run(func() (time.Duration, bool) {
			return p.inner.pingOnce(p.inside, p.inner.mtu, 1500*time.Millisecond)
		}, 200*time.Millisecond, stop)
	})
	// some real traffic every minute, as if somebody opened a page
	done.Go(func() {
		for {
			p.inner.speed(pageURLs, 3*time.Second)
			select {
			case <-stop:
				return
			case <-time.After(time.Minute):
			}
		}
	})

	for time.Since(start) < limit && toServer.quiet() < deadAfter {
		time.Sleep(time.Second)
	}
	r.lasted = min(time.Since(start), limit)
	if quiet := toServer.quiet(); quiet >= deadAfter {
		r.lasted -= quiet
		r.warpLive = toWarp.quiet() < deadAfter/2
	}
	close(stop)
	done.Wait()
	r.loss = toServer.pings.loss()
	r.silence = max(toServer.silence, toServer.quiet())
	return r
}
