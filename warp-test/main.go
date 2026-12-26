// warp-test finds WARP addresses that work on THIS computer's network.
//
// It tests the same path as the WG Tunnel cascade: computer -> WARP -> server -> internet,
// with the files that warp-chain makes in app/ or windows/. Everything runs inside
// the program, so it needs no installation and no administrator rights.
//
//	warp-test [-n 10] [-best 5] [-long 5] [-max 0] [folder with *-server.conf and *-warp-*.conf]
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
	giveUp  = 3 // rounds in a row without a single good address
	bestDir = "best"
)

var (
	count   = flag.Int("n", 10, "how many random addresses to test in one round")
	keep    = flag.Int("best", 5, "how many of the best configs to save")
	long    = flag.Int("long", 5, "minutes to keep each good address open; 0: no long test")
	most    = flag.Int("max", 0, "minutes after which no new address is tested; 0: enough for -best and -long")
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
	i1, site string // a new disguise and the site it looks like; empty: the file's own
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
	outer, err := startTunnel(e.config.withI1(e.i1), e.endpoint, conn.NewDefaultBind())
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
	if r.site != "" {
		return r.line() + "  (" + r.site + ")"
	}
	return r.line()
}

func (r result) line() string {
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

// fromFiles lists every WARP file as it is.
func fromFiles(warps []*config) []entry {
	var list []entry
	for _, warp := range warps {
		list = append(list, entry{endpoint: warp.endpoint, config: warp})
	}
	return list
}

// randomEntries makes up addresses that are not in tested yet, each with one of the
// files in turn. With fresh, each also gets a new disguise instead of the file's.
func randomEntries(warps []*config, tested map[string]bool, fresh bool) ([]entry, error) {
	var list []entry
	for i := range *count {
		endpoint := fmt.Sprintf("%s.%d:%s", subnets[rand.IntN(len(subnets))], 1+rand.IntN(10),
			ports[rand.IntN(len(ports))])
		if tested[endpoint] {
			continue
		}
		tested[endpoint] = true
		e := entry{endpoint: endpoint, config: warps[i%len(warps)]}
		if fresh {
			var err error
			e.site = sites[rand.IntN(len(sites))]
			if e.i1, err = newDisguise(e.site); err != nil {
				return nil, err
			}
		}
		list = append(list, e)
	}
	return list, nil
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

var (
	endpointLine = regexp.MustCompile(`(?m)^Endpoint *=.*$`)
	i1Line       = regexp.MustCompile(`(?m)^I1 *=.*\n`)
	firstSection = regexp.MustCompile(`(?m)^\[Interface\].*\n`)
)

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
		// the same file and disguise that were tested with this address
		text, err := os.ReadFile(r.config.path)
		if err != nil {
			return err
		}
		text = endpointLine.ReplaceAll(text, []byte("Endpoint = "+r.endpoint))
		if r.i1 != "" {
			text = i1Line.ReplaceAll(text, nil)
			text = firstSection.ReplaceAll(text, []byte("${0}I1 = "+r.i1+"\n"))
		}
		if err := os.WriteFile(filepath.Join(out, fmt.Sprintf("%s-warp-%d.conf", name, i+1)), text, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// search is one run of the program: it goes on until it has enough addresses.
type search struct {
	dir      string
	server   *config
	want     int
	deadline time.Time
	out      io.Writer
	best     []result
	// how many times WARP answered, and how many of them the server behind it did not:
	// if that is the usual case, new addresses do not help
	warpLive, serverSilent int
}

func (s *search) finished() bool { return len(s.best) >= s.want || time.Now().After(s.deadline) }

// keep adds an address to the best and saves at once, so stopping the program loses nothing.
func (s *search) keep(r result) error {
	s.best = append(s.best, r)
	return save(s.dir, s.server, s.best)
}

// round tests the list: every address for a few seconds, then the good ones for long.
// It tells whether at least one passed the short test.
func (s *search) round(list []entry) (bool, error) {
	fmt.Fprintf(s.out, "%-22s  %-13s  %-13s  %s\n", "АДРЕС WARP", "ДО WARP", "ДО СЕРВЕРА", "СКОРОСТЬ")
	var good []result
	for _, e := range list {
		if time.Now().After(s.deadline) {
			break
		}
		r := test(e, s.server)
		fmt.Fprintln(s.out, r)
		if r.good() {
			good = append(good, r)
		}
		if r.answers && r.warp.loss() <= maxLoss {
			s.warpLive++
			if r.server.got == 0 {
				s.serverSilent++
			}
		}
	}
	fmt.Fprintln(s.out)
	sort.SliceStable(good, func(i, j int) bool {
		if good[i].speed != good[j].speed {
			return good[i].speed > good[j].speed
		}
		return good[i].server.ms() < good[j].server.ms()
	})
	good = spread(good)

	if *long > 0 && len(good) > 0 {
		fmt.Fprintf(s.out, "Долгая проверка: по %d мин на адрес.\n", *long)
	}
	for _, r := range good {
		if s.finished() {
			break
		}
		if *long > 0 {
			l := testLong(r.entry, s.server, time.Duration(*long)*time.Minute)
			fmt.Fprintln(s.out, l)
			if !l.good() {
				if l.died() && l.warpLive {
					s.serverSilent++
				}
				continue
			}
		}
		if err := s.keep(r); err != nil {
			return true, err
		}
	}
	return len(good) > 0, nil
}

func run(dir string, out io.Writer) error {
	server, warps, err := findConfigs(dir)
	if err != nil {
		return err
	}
	if vpnIsOn(append(warps, server)...) {
		return errors.New("сначала выключи VPN в WG Tunnel")
	}

	want := max(*keep, 1)
	minutes := *most
	if minutes <= 0 {
		// twice the time that the long tests need if nothing fails, and some for the short ones
		minutes = 15 + 2*want*max(*long, 0)
	}
	s := &search{dir: dir, server: server, want: want, out: out,
		deadline: time.Now().Add(time.Duration(minutes) * time.Minute)}
	host, _, _ := net.SplitHostPort(server.endpoint)
	fmt.Fprintf(out, "Сервер %s. Ищу хорошие адреса WARP: %d, не дольше %d минут.\n"+
		"Все VPN должны быть выключены. Можно прервать (Ctrl+C): найденные уже сохранены в папке %s.\n",
		host, want, minutes, bestDir)

	list := fromFiles(warps)
	tested := map[string]bool{}
	for _, e := range list {
		tested[e.endpoint] = true
	}
	random, err := randomEntries(warps, tested, false)
	if err != nil {
		return err
	}
	list = append(list, random...)
	empty := 0
	for n := 1; !s.finished() && len(list) > 0 && empty < giveUp; n++ {
		fmt.Fprintf(out, "\nКруг %d, найдено %d из %d\n", n, len(s.best), want)
		if n > 1 {
			fmt.Fprintln(out, "Маскировка у каждого адреса новая, сайт указан в скобках.")
		}
		some, err := s.round(list)
		if err != nil {
			return err
		}
		if some {
			empty = 0
		} else {
			empty++
		}
		// the disguises from the files had their chance in the first round
		if list, err = randomEntries(warps, tested, true); err != nil {
			return err
		}
	}

	fmt.Fprintln(out)
	if len(s.best) == 0 {
		if s.serverSilent > s.warpLive/2 {
			return errors.New("WARP работает, а сервер через него не отвечает: попробуй конфиги другого сервера")
		}
		return errors.New("хороших адресов не нашлось; проверь, что все VPN выключены, и попроси новые конфиги")
	}
	var names []string
	for _, r := range s.best {
		names = append(names, r.endpoint)
	}
	fmt.Fprintf(out, "Найдено %d из %d: %s\nГотовые конфиги в папке %s: удали старые туннели из WG Tunnel и добавь эти.\n",
		len(s.best), want, strings.Join(names, " "), filepath.Join(dir, bestDir))
	return nil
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
