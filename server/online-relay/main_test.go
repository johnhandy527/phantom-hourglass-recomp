package main

import (
	"bytes"
	"encoding/binary"
	"testing"\n\t"time"
)

func TestFrameRoundTrip(t *testing.T) {
	payload := []byte{0x01, 0x02, 0x03, 0x04}
	var wire bytes.Buffer
	if err := writeFrame(&wire, payload); err != nil { t.Fatal(err) }
	var header [4]byte
	if _, err := wire.Read(header[:]); err != nil { t.Fatal(err) }
	if got := binary.BigEndian.Uint32(header[:]); got != uint32(len(payload)) { t.Fatalf("length = %d", got) }
	got := make([]byte, len(payload))
	if _, err := wire.Read(got); err != nil { t.Fatal(err) }
	if !bytes.Equal(got, payload) { t.Fatalf("payload = %v, want %v", got, payload) }
}

func TestRejectInvalidFrameLengths(t *testing.T) {
	for _, n := range []uint32{0, maxFrameSize + 1} {
		var wire bytes.Buffer
		var header [4]byte
		binary.BigEndian.PutUint32(header[:], n)
		wire.Write(header[:])
		if _, err := readFrame(&wire); err == nil { t.Fatalf("accepted invalid length %d", n) }
	}
}

func TestRoomAllowsExactlyTwoPeers(t *testing.T) {
	b := newBroker()
	host := &peer{send: make(chan []byte, 1)}
	guest := &peer{send: make(chan []byte, 1)}
	extra := &peer{send: make(chan []byte, 1)}
	code, err := b.create(host)
	if err != nil { t.Fatal(err) }
	if _, err := b.join(code, guest); err != nil { t.Fatal(err) }
	if _, err := b.join(code, extra); err == nil { t.Fatal("accepted a third peer") }
}

func TestExpiredRoomCannotBeJoined(t *testing.T) {
	b := newBroker()
	host := &peer{send: make(chan []byte, 1)}
	guest := &peer{send: make(chan []byte, 1)}
	code, err := b.create(host)
	if err != nil { t.Fatal(err) }
	b.mu.Lock()
	b.rooms[code].expires = time.Now().Add(-time.Second)
	b.mu.Unlock()
	if _, err := b.join(code, guest); err == nil { t.Fatal("accepted an expired room") }
}
