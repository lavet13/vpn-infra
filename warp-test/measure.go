package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"sync/atomic"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

// pings counts what was sent and what came back.
type pings struct {
	sent, got int
	total     time.Duration
}

func (p *pings) add(other pings) {
	p.sent += other.sent
	p.got += other.got
	p.total += other.total
}

func (p pings) loss() int {
	if p.sent == 0 {
		return 100
	}
	return 100 * (p.sent - p.got) / p.sent
}

func (p pings) ms() int {
	if p.got == 0 {
		return 0
	}
	return int(p.total.Milliseconds()) / p.got
}

var pingNumber atomic.Uint64

// pingOnce sends one packet of size bytes, headers included, and waits for its answer.
func (t *tunnel) pingOnce(to netip.Addr, size int, wait time.Duration) (time.Duration, bool) {
	sock, err := t.net.DialPingAddr(t.addr, to)
	if err != nil {
		return 0, false
	}
	defer sock.Close()

	number := pingNumber.Add(1)
	data := make([]byte, max(size-28, 8))
	binary.BigEndian.PutUint64(data, number)
	message := icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{Seq: int(number & 0xffff), Data: data}}
	packet, err := message.Marshal(nil)
	if err != nil {
		return 0, false
	}

	// the reader must be waiting before the packet leaves, or it misses the answer
	arrived := make(chan time.Time, 1)
	sock.SetReadDeadline(time.Now().Add(wait))
	go func() {
		defer close(arrived)
		if _, err := sock.Read(make([]byte, 2048)); err == nil {
			arrived <- time.Now()
		}
	}()
	time.Sleep(5 * time.Millisecond)
	start := time.Now()
	if _, err := sock.Write(packet); err != nil {
		return 0, false
	}
	end, ok := <-arrived
	return end.Sub(start), ok
}

// ping sends count packets of size bytes, one after another.
func (t *tunnel) ping(to netip.Addr, size, count int) pings {
	var p pings
	for range count {
		p.sent++
		if took, ok := t.pingOnce(to, size, 1500*time.Millisecond); ok {
			p.got++
			p.total += took
		}
		// a dead address needs no more proof
		if p.sent == 5 && p.got == 0 {
			break
		}
	}
	return p
}

// waitReady waits until the tunnel answers for the first time.
func (t *tunnel) waitReady(to netip.Addr, limit time.Duration) bool {
	for end := time.Now().Add(limit); time.Now().Before(end); {
		if _, ok := t.pingOnce(to, 64, time.Second); ok {
			return true
		}
	}
	return false
}

// load sends many pings at once, about 350 KB each way: some networks let a
// connection start and cut it only after it has carried some data.
func (t *tunnel) load(to netip.Addr, size int) pings {
	const workers, each = 20, 15
	results := make(chan pings)
	for range workers {
		go func() { results <- t.ping(to, size, each) }()
	}
	var sum pings
	for range workers {
		sum.add(<-results)
	}
	return sum
}

// speed downloads for up to limit and returns megabytes per second.
// The addresses are tried in turn: a site may refuse, and that says nothing about the VPN.
func (t *tunnel) speed(urls []string, limit time.Duration) (float64, error) {
	var last error
	for _, url := range urls {
		speed, err := t.download(url, limit)
		if err == nil {
			return speed, nil
		}
		last = err
	}
	return 0, last
}

func (t *tunnel) download(url string, limit time.Duration) (float64, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// first the time to connect, then, once the file goes, the time to download
	stop := time.AfterFunc(8*time.Second, cancel)
	defer stop.Stop()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	client := http.Client{Transport: &http.Transport{DialContext: t.net.DialContext, DisableKeepAlives: true}}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return 0, errors.New("нет ответа")
		}
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d", response.StatusCode)
	}

	stop.Reset(limit)
	start := time.Now()
	bytes, _ := io.Copy(io.Discard, response.Body)
	if bytes < 100_000 {
		return 0, fmt.Errorf("пришло только %d КБ", bytes/1000)
	}
	return float64(bytes) / 1e6 / time.Since(start).Seconds(), nil
}
