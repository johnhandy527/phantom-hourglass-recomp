package main

import (
	"bufio"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	maxFrameSize = 64 * 1024
	roomTTL      = 2 * time.Hour
	codeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
)

type request struct {
	Op   string `json:"op"`
	Code string `json:"code,omitempty"`
}

type response struct {
	OK    bool   `json:"ok"`
	Role  string `json:"role,omitempty"`
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

type peer struct {
	conn net.Conn
	send chan []byte
}

type room struct {
	mu      sync.Mutex
	host    *peer
	guest   *peer
	expires time.Time
	closed  bool
}

type broker struct {
	mu    sync.Mutex
	rooms map[string]*room
}

func newBroker() *broker { return &broker{rooms: make(map[string]*room)} }

func randomCode() (string, error) {
	const length = 12
	buf := make([]byte, length)
	raw := make([]byte, length)
	if _, err := rand.Read(raw); err != nil { return "", err }
	for i, b := range raw { buf[i] = codeAlphabet[int(b)%len(codeAlphabet)] }
	return string(buf), nil
}

func (b *broker) create(p *peer) (string, error) {
	for attempts := 0; attempts < 8; attempts++ {
		code, err := randomCode()
		if err != nil { return "", err }
		b.mu.Lock()
		if _, exists := b.rooms[code]; !exists {
			r := &room{host: p, expires: time.Now().Add(roomTTL)}
			b.rooms[code] = r
			b.mu.Unlock()
			return code, nil
		}
		b.mu.Unlock()
	}
	return "", errors.New("could not allocate a unique room code")
}

func (b *broker) join(code string, p *peer) (*room, error) {
	b.mu.Lock()
	r := b.rooms[strings.ToUpper(strings.TrimSpace(code))]
	b.mu.Unlock()
	if r == nil { return nil, errors.New("room not found or expired") }
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || time.Now().After(r.expires) { return nil, errors.New("room not found or expired") }
	if r.guest != nil { return nil, errors.New("room is full") }
	r.guest = p
	return r, nil
}

func (b *broker) remove(r *room) {
	if r == nil { return }
	r.mu.Lock()
	r.closed = true
	host, guest := r.host, r.guest
	r.mu.Unlock()
	b.mu.Lock()
	for code, candidate := range b.rooms {
		if candidate == r { delete(b.rooms, code); break }
	}
	b.mu.Unlock()
	for _, p := range []*peer{host, guest} {
		if p != nil { _ = p.conn.Close() }
	}
}

func writeJSON(w *bufio.Writer, v response) error {
	if err := json.NewEncoder(w).Encode(v); err != nil { return err }
	return w.Flush()
}

func readFrame(r io.Reader) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil { return nil, err }
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > maxFrameSize { return nil, fmt.Errorf("invalid frame size %d", n) }
	payload := make([]byte, int(n))
	_, err := io.ReadFull(r, payload)
	return payload, err
}

func writeFrame(w io.Writer, payload []byte) error {
	if len(payload) == 0 || len(payload) > maxFrameSize { return errors.New("invalid frame size") }
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(payload)))
	if _, err := w.Write(header[:]); err != nil { return err }
	_, err := w.Write(payload)
	return err
}

func relay(src io.Reader, other *peer) {
	for {
		payload, err := readFrame(src)
		if err != nil { return }
		select {
		case other.send <- payload:
		case <-time.After(2 * time.Second):
			return // bounded backpressure: disconnect rather than grow memory without limit
		}
	}
}

func writer(p *peer) {
	for payload := range p.send {
		if err := writeFrame(p.conn, payload); err != nil { return }
	}
}

func serveClient(b *broker, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	reader := bufio.NewReaderSize(conn, 1025)
	lineBytes, err := reader.ReadSlice('\n')
	if err != nil || len(lineBytes) > 1024 { return }
	line := string(lineBytes)
	var req request
	if err := json.Unmarshal([]byte(line), &req); err != nil { _ = writeJSON(bufio.NewWriter(conn), response{Error:"invalid request"}); return }
	_ = conn.SetDeadline(time.Time{})

	p := &peer{conn: conn, send: make(chan []byte, 64)}
	var r *room
	var role string
	switch req.Op {
	case "create":
		code, err := b.create(p)
		if err != nil { _ = writeJSON(bufio.NewWriter(conn), response{Error:err.Error()}); return }
		role = "host"
		if err := writeJSON(bufio.NewWriter(conn), response{OK:true, Role:role, Code:code}); err != nil { b.removeRoomByPeer(p); return }
		r = b.roomByPeer(p)
	case "join":
		var err error
		r, err = b.join(req.Code, p)
		if err != nil { _ = writeJSON(bufio.NewWriter(conn), response{Error:err.Error()}); return }
		role = "guest"
		if err := writeJSON(bufio.NewWriter(conn), response{OK:true, Role:role}); err != nil { b.remove(r); return }
	default:
		_ = writeJSON(bufio.NewWriter(conn), response{Error:"op must be create or join"})
		return
	}

	_ = conn.SetDeadline(time.Time{})
	r.mu.Lock()
	var other *peer
	if role == "host" { other = r.guest } else { other = r.host }
	r.mu.Unlock()
	if other == nil {
		// Wait for the second peer without reading application frames yet.
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			r.mu.Lock()
			if role == "host" { other = r.guest } else { other = r.host }
			closed := r.closed
			r.mu.Unlock()
			if other != nil || closed { break }
			time.Sleep(50 * time.Millisecond)
		}
	}
	if other == nil { b.remove(r); return }
	go writer(p)
	relay(reader, other)
	b.remove(r)
}

func (b *broker) roomByPeer(p *peer) *room {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range b.rooms {
		r.mu.Lock()
		found := r.host == p || r.guest == p
		r.mu.Unlock()
		if found { return r }
	}
	return nil
}

func (b *broker) removeRoomByPeer(p *peer) { b.remove(b.roomByPeer(p)) }

func main() {
	addr := flag.String("listen", "127.0.0.1:7443", "TLS listen address")
	cert := flag.String("cert", "", "TLS certificate PEM")
	key := flag.String("key", "", "TLS private key PEM")
	flag.Parse()
	if *cert == "" || *key == "" { log.Fatal("TLS is required: provide -cert and -key") }
	pair, err := tls.LoadX509KeyPair(*cert, *key)
	if err != nil { log.Fatalf("load TLS identity: %v", err) }
	ln, err := tls.Listen("tcp", *addr, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13})
	if err != nil { log.Fatalf("listen: %v", err) }
	defer ln.Close()
	log.Printf("online relay listening on %s (TLS 1.3)", *addr)
	b := newBroker()
	for {
		conn, err := ln.Accept()
		if err != nil { log.Printf("accept: %v", err); continue }
		go serveClient(b, conn)
	}
}
