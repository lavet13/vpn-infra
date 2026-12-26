package main

import (
	"bufio"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// config is one .conf file, ready to be given to the tunnel library.
type config struct {
	path     string
	addr     netip.Addr // IPv4 address inside the tunnel
	mtu      int
	endpoint string
	device   []string // "key=value" lines about this side
	peer     []string // the same about the other side, without the endpoint
}

var wordStart = regexp.MustCompile(`([a-z])([A-Z])`)

// readConfig turns "PrivateKey = base64" into "private_key=hex", and so on.
func readConfig(path string) (*config, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	c := &config{path: path, mtu: 1280}
	section := ""
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(lines.Text(), "\ufeff"))
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			section = strings.ToLower(line)
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)

		switch key {
		case "Address":
			for _, part := range strings.Split(value, ",") {
				ip, _, _ := strings.Cut(strings.TrimSpace(part), "/")
				if addr, err := netip.ParseAddr(ip); err == nil && addr.Is4() {
					c.addr = addr
				}
			}
			continue
		case "MTU":
			if c.mtu, err = strconv.Atoi(value); err != nil {
				return nil, fmt.Errorf("%s: MTU: %w", path, err)
			}
			continue
		case "Endpoint":
			c.endpoint = value
			continue
		case "PersistentKeepalive":
			c.peer = append(c.peer, "persistent_keepalive_interval="+value)
			continue
		case "DNS", "AllowedIPs", "ListenPort", "FwMark", "Table", "PreUp", "PostUp", "PreDown", "PostDown":
			continue
		}

		if strings.HasSuffix(key, "Key") {
			raw, err := base64.StdEncoding.DecodeString(value)
			if err != nil || len(raw) != 32 {
				return nil, fmt.Errorf("%s: bad %s", path, key)
			}
			value = hex.EncodeToString(raw)
		}
		switch strings.ToLower(value) {
		case "on":
			value = "true"
		case "off":
			value = "false"
		}
		setting := strings.ToLower(wordStart.ReplaceAllString(key, "${1}_${2}")) + "=" + value
		if section == "[peer]" {
			c.peer = append(c.peer, setting)
		} else {
			c.device = append(c.device, setting)
		}
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	if !c.addr.IsValid() || c.endpoint == "" {
		return nil, fmt.Errorf("%s: no Address or Endpoint", path)
	}
	return c, nil
}

// withI1 returns the same config with another disguise; an empty one changes nothing.
func (c *config) withI1(i1 string) *config {
	if i1 == "" {
		return c
	}
	other := *c
	other.device = []string{"i1=" + i1}
	for _, line := range c.device {
		if !strings.HasPrefix(line, "i1=") {
			other.device = append(other.device, line)
		}
	}
	return &other
}

// settings puts the lines in the order the library wants: public_key starts a peer.
func (c *config) settings(endpoint string) string {
	var public string
	var rest []string
	for _, line := range c.peer {
		if strings.HasPrefix(line, "public_key=") {
			public = line
		} else {
			rest = append(rest, line)
		}
	}
	all := append([]string{}, c.device...)
	all = append(all, public, "endpoint="+endpoint, "allowed_ip=0.0.0.0/0")
	all = append(all, rest...)
	return strings.Join(all, "\n") + "\n"
}
