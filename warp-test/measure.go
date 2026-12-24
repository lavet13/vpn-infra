package main

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/netip"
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

var pingNumber int

// pingOnce sends one packet of size bytes, headers included, and waits for its answer.
func (t *tunnel) pingOnce(to netip.Addr, size int, wait time.Duration) (time.Duration, bool) {
	sock, err := t.net.DialPingAddr(t.addr, to)
	if err != nil {
		return 0, false
	}
	defer sock.Close()

	pingNumber++
	data := make([]byte, max(size-28, 8))
	binary.BigEndian.PutUint64(data, uint64(pingNumber))
	message := icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{Seq: pingNumber & 0xffff, Data: data}}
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

// speed downloads for up to limit and returns megabytes per second.
func (t *tunnel) speed(url string, limit time.Duration) float64 {
	ctx, cancel := context.WithTimeout(context.Background(), limit+5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0
	}
	client := http.Client{Transport: &http.Transport{DialContext: t.net.DialContext, DisableKeepAlives: true}}
	response, err := client.Do(request)
	if err != nil {
		return 0
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 0
	}

	start := time.Now()
	stop := time.AfterFunc(limit, cancel)
	defer stop.Stop()
	bytes, _ := io.Copy(io.Discard, response.Body)
	return float64(bytes) / 1e6 / time.Since(start).Seconds()
}
