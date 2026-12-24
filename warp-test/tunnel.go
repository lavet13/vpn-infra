package main

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"sync"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun/netstack"
)

// tunnel lives only inside this program: the system gets no network adapter and
// no routes, so no administrator rights are needed.
type tunnel struct {
	net  *netstack.Net
	addr netip.Addr
	mtu  int
	dev  *device.Device
}

// startTunnel starts c with the given endpoint. bind decides how its packets
// leave: straight to the internet, or through another tunnel.
func startTunnel(c *config, endpoint string, bind conn.Bind) (*tunnel, error) {
	nic, stack, err := netstack.CreateNetTUN([]netip.Addr{c.addr}, []netip.Addr{netip.MustParseAddr("1.1.1.1")}, c.mtu)
	if err != nil {
		return nil, err
	}
	dev := device.NewDevice(newQuietTun(nic), bind, device.NewLogger(device.LogLevelSilent, ""))
	if err := dev.IpcSet(c.settings(endpoint)); err != nil {
		dev.Close()
		return nil, err
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return nil, err
	}
	return &tunnel{net: stack, addr: c.addr, mtu: c.mtu, dev: dev}, nil
}

func (t *tunnel) stop() { t.dev.Close() }

// quietTun leaves the built-in network stack open on Close: closing it while a
// connection still sends something would crash the program.
type quietTun struct {
	tun.Device
	packets chan []byte
	closed  chan struct{}
	once    sync.Once
}

func newQuietTun(inner tun.Device) *quietTun {
	t := &quietTun{Device: inner, packets: make(chan []byte), closed: make(chan struct{})}
	go func() {
		for {
			buf := make([]byte, 2048)
			sizes := []int{0}
			if _, err := inner.Read([][]byte{buf}, sizes, 0); err != nil {
				return
			}
			select {
			case t.packets <- buf[:sizes[0]]:
			case <-t.closed: // keep reading, so nothing in the stack gets stuck
			}
		}
	}()
	return t
}

func (t *quietTun) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	select {
	case packet := <-t.packets:
		sizes[0] = copy(bufs[0][offset:], packet)
		return 1, nil
	case <-t.closed:
		return 0, os.ErrClosed
	}
}

func (t *quietTun) Close() error {
	t.once.Do(func() { close(t.closed) })
	return nil
}

// innerBind sends the packets of one tunnel through another one.
type innerBind struct {
	outer *tunnel
	mu    sync.Mutex
	sock  net.PacketConn
}

func (b *innerBind) Open(uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sock != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	sock, err := b.outer.net.ListenUDPAddrPort(netip.AddrPortFrom(b.outer.addr, 0))
	if err != nil {
		return nil, 0, err
	}
	b.sock = sock
	receive := func(bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		n, from, err := sock.ReadFrom(bufs[0])
		if err != nil {
			return 0, net.ErrClosed
		}
		sizes[0] = n
		addr := from.(*net.UDPAddr).AddrPort()
		eps[0] = &conn.StdNetEndpoint{AddrPort: netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())}
		return 1, nil
	}
	return []conn.ReceiveFunc{receive}, uint16(sock.LocalAddr().(*net.UDPAddr).Port), nil
}

func (b *innerBind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sock == nil {
		return nil
	}
	err := b.sock.Close()
	b.sock = nil
	return err
}

func (b *innerBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	b.mu.Lock()
	sock := b.sock
	b.mu.Unlock()
	if sock == nil {
		return net.ErrClosed
	}
	std, ok := ep.(*conn.StdNetEndpoint)
	if !ok {
		return errors.New("wrong endpoint type")
	}
	for _, buf := range bufs {
		if _, err := sock.WriteTo(buf, net.UDPAddrFromAddrPort(std.AddrPort)); err != nil {
			return err
		}
	}
	return nil
}

func (b *innerBind) ParseEndpoint(s string) (conn.Endpoint, error) {
	addr, err := netip.ParseAddrPort(s)
	if err != nil {
		return nil, err
	}
	return &conn.StdNetEndpoint{AddrPort: addr}, nil
}

func (b *innerBind) SetMark(uint32) error { return nil }
func (b *innerBind) BatchSize() int       { return 1 }
