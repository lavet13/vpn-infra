package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// the same list as in scripts/warp-gen
var sites = strings.Fields(`
	akbars.ru babyblog.ru dnevnik.ru edimdoma.ru is74.ru ivi.ru
	kopilkaurokov.ru naked-science.ru nplus1.ru obrazovaka.ru sdamgia.ru
	skyeng.ru uchi.ru mail.ru ozon.ru dzen.ru yandex.ru`)

// newDisguise returns an I1 value that looks like the start of a visit to site.
// It is only a packet sent before the real ones: WARP drops it and the server
// never sees it, so nobody else has to know about the change.
func newDisguise(site string) (string, error) {
	id := make([]byte, 1)
	rand.Read(id)
	packet, err := quicInitial(site, id)
	if err != nil {
		return "", err
	}
	return "<b 0x" + hex.EncodeToString(packet) + ">", nil
}

// quicInitial makes the same packet as quic_i1 in scripts/warp-gen: a QUIC Initial
// whose keys come from the packet itself (RFC 9001, 5.2), so a filter can decrypt it
// and finds the site in the server name.
func quicInitial(site string, id []byte) ([]byte, error) {
	// TLS ClientHello with a single extension: the server name
	name := slices.Concat([]byte{0}, u16(len(site)), []byte(site))
	sni := slices.Concat(u16(0), u16(len(name)+2), u16(len(name)), name)
	tail := slices.Concat([]byte{0}, u16(0), []byte{0}, u16(len(sni)), sni)
	// only its first byte and the part after the random (offset 38) are sent
	payload := slices.Concat([]byte{6, 0, 1, 1, 6}, varint(38), varint(len(tail)), tail)

	salt, err := hex.DecodeString("38762cf7f55934b34d179ae6a4c80cadccbb7f0a")
	if err != nil {
		return nil, err
	}
	initial, err := hkdf.Extract(sha256.New, id, salt)
	if err != nil {
		return nil, err
	}
	secret, err := expand(initial, "client in", 32)
	if err != nil {
		return nil, err
	}
	key, err1 := expand(secret, "quic key", 16)
	iv, err2 := expand(secret, "quic iv", 12)
	hp, err3 := expand(secret, "quic hp", 16)
	if err := firstError(err1, err2, err3); err != nil {
		return nil, err
	}
	block, err1 := aes.NewCipher(key)
	hpBlock, err2 := aes.NewCipher(hp)
	if err := firstError(err1, err2); err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	// packet number 0 in one byte
	head := slices.Concat([]byte{0xc0, 0, 0, 0, 1, byte(len(id))}, id, []byte{0, 0},
		varint(1+len(payload)+gcm.Overhead()), []byte{0})
	body := gcm.Seal(nil, iv, payload, head)

	// header protection hides the low bits of the first byte and the packet number
	mask := make([]byte, aes.BlockSize)
	hpBlock.Encrypt(mask, body[3:19])
	head[0] ^= mask[0] & 0x0f
	head[len(head)-1] ^= mask[1]
	return append(head, body...), nil
}

// expand is HKDF-Expand-Label from TLS 1.3.
func expand(secret []byte, label string, size int) ([]byte, error) {
	label = "tls13 " + label
	info := string(u16(size)) + string([]byte{byte(len(label))}) + label + "\x00"
	return hkdf.Expand(sha256.New, secret, info, size)
}

func u16(n int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(n)) }

// varint is a QUIC number: one byte below 64, two bytes above.
func varint(n int) []byte {
	if n < 64 {
		return []byte{byte(n)}
	}
	return u16(n | 0x4000)
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return fmt.Errorf("disguise: %w", err)
		}
	}
	return nil
}
