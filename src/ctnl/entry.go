package ctnl

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"time"

	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

type Entry struct {
	Original Tuple
	Reply    Tuple
}

func (t Tuple) Source() netip.AddrPort {
	return t.src
}

func (t Tuple) Destination() netip.AddrPort {
	return t.dst
}

type Finder struct {
	timeout time.Duration
	idle    chan *netlink.Conn
	mu      sync.Mutex
	closed  bool
}

func NewFinder(sockets int, timeout time.Duration) *Finder {
	return &Finder{timeout: timeout, idle: make(chan *netlink.Conn, max(sockets, 1))}
}

func (f *Finder) Find(t Tuple, dir Direction) (Entry, bool, error) {
	if !dir.valid() {
		return Entry{}, false, errTupleDirection
	}
	if err := t.check(); err != nil {
		return Entry{}, false, err
	}
	m, err := lookupRequest(t, dir)
	if err != nil {
		return Entry{}, false, err
	}
	c, err := f.take()
	if err != nil {
		return Entry{}, false, err
	}
	_ = c.SetDeadline(time.Now().Add(f.timeout))
	msgs, err := c.Execute(m)
	switch {
	case errors.Is(err, unix.ENOENT):
		f.put(c)
		return Entry{}, false, nil
	case err != nil:
		_ = c.Close()
		return Entry{}, false, err
	}
	f.put(c)
	if len(msgs) == 0 || len(msgs[0].Data) < 4 {
		return Entry{}, false, errors.New("conntrack lookup returned no entry")
	}
	e, err := parseEntry(msgs[0].Data[4:])
	if err != nil {
		return Entry{}, false, err
	}
	return e, true, nil
}

func (f *Finder) take() (*netlink.Conn, error) {
	select {
	case c := <-f.idle:
		return c, nil
	default:
		return dial()
	}
}

func (f *Finder) put(c *netlink.Conn) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		select {
		case f.idle <- c:
			return
		default:
		}
	}
	_ = c.Close()
}

func (f *Finder) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for {
		select {
		case c := <-f.idle:
			_ = c.Close()
		default:
			return
		}
	}
}

func parseEntry(b []byte) (Entry, error) {
	ad, err := netlink.NewAttributeDecoder(b)
	if err != nil {
		return Entry{}, err
	}
	ad.ByteOrder = binary.BigEndian
	var e Entry
	var orig, reply bool
	for ad.Next() {
		switch ad.Type() {
		case attrTupleOrig:
			ad.Nested(func(nested *netlink.AttributeDecoder) error {
				e.Original, orig = parseTuple(nested)
				return nil
			})
		case attrTupleReply:
			ad.Nested(func(nested *netlink.AttributeDecoder) error {
				e.Reply, reply = parseTuple(nested)
				return nil
			})
		}
	}
	if err := ad.Err(); err != nil {
		return Entry{}, err
	}
	if !orig || !reply {
		return Entry{}, errors.New("conntrack entry without both tuples")
	}
	return e, nil
}

func parseTuple(ad *netlink.AttributeDecoder) (Tuple, bool) {
	var t Tuple
	var src, dst netip.Addr
	var sport, dport uint16
	for ad.Next() {
		switch ad.Type() {
		case attrTupleIP:
			ad.Nested(func(ip *netlink.AttributeDecoder) error {
				for ip.Next() {
					a, _ := netip.AddrFromSlice(ip.Bytes())
					switch ip.Type() {
					case attrIPv4Src, attrIPv6Src:
						src = a
					case attrIPv4Dst, attrIPv6Dst:
						dst = a
					}
				}
				return nil
			})
		case attrTupleProto:
			ad.Nested(func(proto *netlink.AttributeDecoder) error {
				proto.ByteOrder = binary.BigEndian
				for proto.Next() {
					switch proto.Type() {
					case attrProtoNum:
						t.proto = proto.Uint8()
					case attrProtoSrcPort:
						sport = proto.Uint16()
					case attrProtoDstPort:
						dport = proto.Uint16()
					}
				}
				return nil
			})
		}
	}
	t.src = netip.AddrPortFrom(src, sport)
	t.dst = netip.AddrPortFrom(dst, dport)
	return t, t.check() == nil
}
