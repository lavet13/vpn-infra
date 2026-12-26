// warp-test finds WARP addresses that work on THIS computer's network.
//
// It tests the same path as the WG Tunnel cascade: computer -> WARP -> server -> internet,
// with the files that warp-chain makes in app/ or windows/. Everything runs inside
// the program, so it needs no installation and no administrator rights.
//
//	warp-test [-n 10] [-best 5] [-long 5] [folder with *-server.conf and *-warp-*.conf]
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
)

// the same lists as in scripts/warp-gen
var subnets = strings.Fields(`
	162.159.192 162.159.195 188.114.96 188.114.97 188.114.98 188.114.99
	8.6.112 8.34.70 8.34.146 8.35.211 8.39.125 8.39.204 8.39.214 8.47.69`)

var ports = strings.Fields(`
	500 854 859 864 878 880 890 891 894 903 908 928 934 939 942 943 945 946
	955 968 987 988 1002 1010 1014 1018 1070 1074 1180 1387 1701 1843 2371
	2408 2506 3138 3476 3581 3854 4177 4198 4233 4500 5279 5956 7103 7152
	7156 7281 7559 8319 8742 8854 8886`)

var speedURLs = []string{
	"https://speed.cloudflare.com/__down?bytes=25000000",
	"https://proof.ovh.net/files/100Mb.dat",
	"http://speedtest.tele2.net/100MB.zip",
}

// what the long test opens every minute; small, because mobile data costs money
var pageURLs = []string{"https://speed.cloudflare.com/__down?bytes=5000000"}

const (
	maxLoss = 5 // percent; an address that loses more is never recommended
	bestDir = "best"
)

var (
	count   = flag.Int("n", 10, "how many random addresses to test besides those in the files")
	keep    = flag.Int("best", 5, "how many of the best configs to save")
	long    = flag.Int("long", 5, "minutes to keep each good address open; 0: no long test")
	url     = flag.String("url", "", "file for the speed test, instead of the usual ones")
	warpDNS = netip.MustParseAddr("1.0.0.1")
)

type result struct {
	entry
	answers      bool
	warp, server pings
	speed        float64
	speedErr     error
}

func (r result) good() bool {
	return r.answers && r.server.got > 0 && r.warp.loss() <= maxLoss && r.server.loss() <= maxLoss
}

// entry is a WARP address together with the file whose keys and disguise it is used with.
type entry struct {
	endpoint string
	config   *config
}

// path is an open connection: outer goes to WARP, inner goes through it to the server.
type path struct {
	outer, inner *tunnel
	inside       netip.Addr // the server's address in its own VPN
}

func (p *path) stop() {
	if p.inner != nil {
		p.inner.stop()
	}
	if p.outer != nil {
		p.outer.stop()
	}
}

// connect opens the whole path. If something does not answer, ok is false, and
// p shows how far it got: outer is set when WARP answers, inner never without it.
func connect(e entry, server *config) (p *path, ok bool) {
	p = &path{}
	outer, err := startTunnel(e.config, e.endpoint, conn.NewDefaultBind())
	if err != nil {
		return p, false
	}
	if !outer.waitReady(warpDNS, 8*time.Second) {
		outer.stop()
		return p, false
	}
	p.outer = outer
	if p.inner, err = startTunnel(server, server.endpoint, &innerBind{outer: outer}); err != nil {
		return p, false
	}
	// the server is always the .1 of the client's network: 10.9.9.6 -> 10.9.9.1
	ip := server.addr.As4()
	ip[3] = 1
	p.inside = netip.AddrFrom4(ip)
	return p, p.inner.waitReady(p.inside, 8*time.Second)
}

// test measures one address: first WARP alone, then the server through it.
func test(e entry, server *config) result {
	r := result{entry: e}
	p, ok := connect(e, server)
	defer p.stop()
	if r.answers = p.outer != nil; !r.answers {
		return r
	}
	r.warp = p.outer.ping(warpDNS, 1000, 20)
	if !ok {
		return r
	}
	r.server = p.inner.ping(p.inside, p.inner.mtu, 20)
	r.server.add(p.inner.load(p.inside, p.inner.mtu))
	if r.server.loss() > maxLoss {
		return r // already bad, the download would only take time
	}
	r.speed, r.speedErr = p.inner.speed(speedURLs, 6*time.Second)
	// and once more: the download could have been the last thing that got through
	r.server.add(p.inner.load(p.inside, p.inner.mtu))
	return r
}

func (r result) String() string {
	if !r.answers {
		return fmt.Sprintf("%-22s  не отвечает", r.endpoint)
	}
	line := fmt.Sprintf("%-22s  %4d%% %4d мс", r.endpoint, r.warp.loss(), r.warp.ms())
	if r.server.sent == 0 {
		return line + "   сервер не отвечает"
	}
	line += fmt.Sprintf("  %4d%% %4d мс", r.server.loss(), r.server.ms())
	switch {
	case r.speed > 0:
		line += fmt.Sprintf("  %5.1f МБ/с", r.speed)
	case r.speedErr != nil:
		line += "  не измерена: " + r.speedErr.Error()
	}
	if r.good() {
		line += "  OK"
	}
	return line
}

// findConfigs looks for the files in the folder: one server and its WARP entries.
func findConfigs(dir string) (server *config, warps []*config, err error) {
	servers, _ := filepath.Glob(filepath.Join(dir, "*-server.conf"))
	switch len(servers) {
	case 0:
		return nil, nil, fmt.Errorf("в папке %s нет файла *-server.conf; положи программу рядом с конфигами", dir)
	case 1:
	default:
		return nil, nil, fmt.Errorf("в папке %s несколько файлов *-server.conf; оставь один", dir)
	}
	if server, err = readConfig(servers[0]); err != nil {
		return nil, nil, err
	}
	name := strings.TrimSuffix(filepath.Base(servers[0]), "-server.conf")
	paths, _ := filepath.Glob(filepath.Join(dir, name+"-warp-*.conf"))
	for _, path := range paths {
		warp, err := readConfig(path)
		if err != nil {
			return nil, nil, err
		}
		warps = append(warps, warp)
	}
	if len(warps) == 0 {
		return nil, nil, fmt.Errorf("в папке %s нет файлов %s-warp-*.conf", dir, name)
	}
	return server, warps, nil
}

// vpnIsOn tells if the traffic already goes through one of these tunnels, or through
// another client of the same server: they all have addresses from one /24 network.
func vpnIsOn(configs ...*config) bool {
	var ips []net.IP
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		if ip, ok := addr.(*net.IPNet); ok {
			ips = append(ips, ip.IP)
		}
	}
	// Android does not give the list above to programs, but tells the own address
	// of a connection. Nothing is sent: UDP has no handshake
	if sock, err := net.Dial("udp4", configs[0].endpoint); err == nil {
		ips = append(ips, sock.LocalAddr().(*net.UDPAddr).IP)
		sock.Close()
	}
	return slices.ContainsFunc(ips, func(ip net.IP) bool {
		return slices.ContainsFunc(configs, func(c *config) bool {
			network := net.IPNet{IP: c.addr.AsSlice(), Mask: net.CIDRMask(24, 32)}
			return network.Contains(ip)
		})
	})
}

// entries lists what to test: every file as it is, then random addresses, each
// with one of the files in turn.
func entries(warps []*config) []entry {
	var list []entry
	add := func(endpoint string, c *config) {
		if !slices.ContainsFunc(list, func(e entry) bool { return e.endpoint == endpoint }) {
			list = append(list, entry{endpoint, c})
		}
	}
	for _, warp := range warps {
		add(warp.endpoint, warp)
	}
	for i := range *count {
		add(fmt.Sprintf("%s.%d:%s", subnets[rand.IntN(len(subnets))], 1+rand.IntN(10),
			ports[rand.IntN(len(ports))]), warps[i%len(warps)])
	}
	return list
}

// spread keeps the order but takes one address from each range first: when a
// network blocks a range, the spare addresses from another one still work.
func spread(good []result) []result {
	var sorted []result
	for len(good) > 0 {
		seen := map[string]bool{}
		var rest []result
		for _, r := range good {
			part := strings.SplitN(r.endpoint, ".", 3)
			if name := part[0] + "." + part[1]; !seen[name] {
				seen[name] = true
				sorted = append(sorted, r)
			} else {
				rest = append(rest, r)
			}
		}
		good = rest
	}
	return sorted
}

var endpointLine = regexp.MustCompile(`(?m)^Endpoint *=.*$`)

// save writes the server config and the best entries to the folder best, ready to import.
func save(dir string, server *config, best []result) error {
	out := filepath.Join(dir, bestDir)
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	base := filepath.Base(server.path)
	text, err := os.ReadFile(server.path)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, base), text, 0o600); err != nil {
		return err
	}
	name := strings.TrimSuffix(base, "-server.conf")
	for i, r := range best {
		// the same file that was tested with this address: files differ in the site they look like
		text, err := os.ReadFile(r.config.path)
		if err != nil {
			return err
		}
		text = endpointLine.ReplaceAll(text, []byte("Endpoint = "+r.endpoint))
		if err := os.WriteFile(filepath.Join(out, fmt.Sprintf("%s-warp-%d.conf", name, i+1)), text, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func run(dir string, out io.Writer) error {
	server, warps, err := findConfigs(dir)
	if err != nil {
		return err
	}
	if vpnIsOn(append(warps, server)...) {
		return errors.New("сначала выключи VPN в WG Tunnel")
	}

	list := entries(warps)
	host, _, _ := net.SplitHostPort(server.endpoint)
	fmt.Fprintf(out, "Сервер %s, адресов WARP: %d, до %d минут. Все VPN должны быть выключены.\n\n",
		host, len(list), len(list)/2+1)
	fmt.Fprintf(out, "%-22s  %-13s  %-13s  %s\n", "АДРЕС WARP", "ДО WARP", "ДО СЕРВЕРА", "СКОРОСТЬ")

	var good []result
	for _, e := range list {
		r := test(e, server)
		fmt.Fprintln(out, r)
		if r.good() {
			good = append(good, r)
		}
	}
	fmt.Fprintln(out)
	if len(good) == 0 {
		return errors.New("хорошего адреса нет; запусти ещё раз, случайные адреса будут другими")
	}
	sort.SliceStable(good, func(i, j int) bool {
		if good[i].speed != good[j].speed {
			return good[i].speed > good[j].speed
		}
		return good[i].server.ms() < good[j].server.ms()
	})
	good = spread(good)
	limit := max(*keep, 1)

	var best []result
	if *long <= 0 {
		best = good[:min(limit, len(good))]
		if err := save(dir, server, best); err != nil {
			return err
		}
	} else if best, err = longTests(dir, server, good, limit, out); err != nil {
		return err
	}

	var names []string
	for _, r := range best {
		names = append(names, r.endpoint)
	}
	fmt.Fprintf(out, "Лучшие: %s\nГотовые конфиги в папке %s: удали старые туннели из WG Tunnel и добавь эти.\n",
		strings.Join(names, " "), filepath.Join(dir, bestDir))
	return nil
}

// longTests keeps the good addresses open one after another until enough of them hold.
func longTests(dir string, server *config, good []result, limit int, out io.Writer) ([]result, error) {
	fmt.Fprintf(out, "Долгая проверка: по %d мин на адрес, пока не наберётся %d хороших. Оборвавшиеся отсеиваются.\n"+
		"Можно прервать (Ctrl+C): прошедшие проверку уже сохранены в папке %s.\n\n",
		*long, min(limit, len(good)), bestDir)
	var best []result
	serverSilent := 0
	for _, r := range good {
		l := testLong(r.entry, server, time.Duration(*long)*time.Minute)
		fmt.Fprintln(out, l)
		if l.died() && l.warpLive {
			serverSilent++
		}
		if !l.good() {
			continue
		}
		best = append(best, r)
		if err := save(dir, server, best); err != nil {
			return nil, err
		}
		if len(best) == limit {
			break
		}
	}
	fmt.Fprintln(out)
	if len(best) == 0 {
		if serverSilent > len(good)/2 {
			return nil, errors.New("WARP работает, а сервер через него пропадает: попробуй конфиги другого сервера")
		}
		return nil, errors.New("ни один адрес не выдержал долгую проверку; запусти ещё раз, случайные адреса будут другими")
	}
	return best, nil
}

func main() {
	// Termux starts programs through the system loader, and then their own path
	// comes as an extra first argument. A real first argument is an option or a folder
	if len(os.Args) > 1 {
		if info, err := os.Stat(os.Args[1]); err == nil && info.Mode().IsRegular() {
			os.Args = slices.Delete(os.Args, 1, 2)
		}
	}
	flag.Parse()
	if *url != "" {
		speedURLs = []string{*url}
		pageURLs = speedURLs
	}
	dir := flag.Arg(0)
	if dir == "" {
		dir = "."
		// a double click may start the program in another folder
		if exe, err := os.Executable(); err == nil && runtime.GOOS == "windows" {
			dir = filepath.Dir(exe)
		}
	}
	code := 0
	// the same text goes to a file, to be sent to whoever runs the server; it has no keys
	var out io.Writer = os.Stdout
	if log, err := os.Create(filepath.Join(dir, "warp-test.txt")); err == nil {
		defer log.Close()
		out = io.MultiWriter(os.Stdout, log)
	}
	if err := run(dir, out); err != nil {
		fmt.Fprintln(out, "Ошибка:", err)
		code = 1
	}
	if runtime.GOOS == "windows" {
		fmt.Print("\nНажми Enter, чтобы закрыть.")
		fmt.Scanln()
	}
	os.Exit(code)
}
