package main

import (
	"encoding/hex"
	"testing"
)

// the packet was made by quic_i1 in scripts/warp-gen with DCID=5a
func TestSamePacketAsWarpGen(t *testing.T) {
	const want = "cf00000001015a00002e74f90f69d0b6eceb5fe99d5ffbc5ce1cbfc2e622a173bcd3b04c786b250f6223142c57e4f00bae1d079d474f1f23"
	got, err := quicInitial("ozon.ru", []byte{0x5a})
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(got) != want {
		t.Errorf("got  %x\nwant %s", got, want)
	}
}
