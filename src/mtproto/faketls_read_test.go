package mtproto

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"testing"
)

type chunkedConn struct {
	net.Conn
	data []byte
	end  error
}

func (c *chunkedConn) Read(p []byte) (int, error) {
	if len(c.data) == 0 {
		return 0, c.end
	}
	n := copy(p, c.data[:min(7000, len(c.data))])
	c.data = c.data[n:]
	return n, nil
}

func tlsRecordOf(typ byte, size int) []byte {
	rec := []byte{typ, 3, 3, byte(size >> 8), byte(size)}
	for i := range size {
		rec = append(rec, byte(i%251))
	}
	return rec
}

func TestFakeTLSReadHandsOutOneRecordAtATime(t *testing.T) {
	for _, c := range []struct {
		record, buffer int
		reads          []int
	}{
		{0, 100, []int{0}},
		{0, 0, []int{0}},
		{99, 100, []int{99}},
		{100, 100, []int{100}},
		{101, 100, []int{100, 1}},
		{250, 100, []int{100, 100, 50}},
		{16635, relayBufSize, []int{16635}},
		{16635, 16634, []int{16634, 1}},
	} {
		t.Run(fmt.Sprintf("%d bytes into %d", c.record, c.buffer), func(t *testing.T) {
			record := tlsRecordOf(tlsRecordAppData, c.record)
			conn := &FakeTLSConn{Conn: &chunkedConn{
				data: slices.Concat(record, tlsRecordOf(tlsRecordChangeCipher, 1), record),
				end:  io.EOF,
			}}
			for range 2 {
				var got []byte
				for _, want := range c.reads {
					buf := make([]byte, c.buffer)
					n, err := conn.Read(buf)
					if n != want || err != nil {
						t.Fatalf("read = %d, %v; want %d bytes", n, err, want)
					}
					got = append(got, buf[:n]...)
				}
				if !bytes.Equal(got, record[5:]) {
					t.Fatal("the record came out changed")
				}
			}
			if n, err := conn.Read(make([]byte, 8)); n != 0 || err != io.EOF {
				t.Fatalf("read after the last record = %d, %v; want EOF", n, err)
			}
		})
	}
}

func TestFakeTLSReadReturnsNoBytesFromABrokenRecord(t *testing.T) {
	reset := errors.New("connection reset by peer")
	data := tlsRecordOf(tlsRecordAppData, 20)
	cipher := tlsRecordOf(tlsRecordChangeCipher, 1)
	for name, c := range map[string]struct {
		in   []byte
		end  error
		want string
	}{
		"nothing":                       {nil, io.EOF, "EOF"},
		"part of a header":              {data[:4], io.EOF, "unexpected EOF"},
		"a header alone":                {data[:5], io.EOF, "EOF"},
		"part of a payload":             {data[:24], io.EOF, "unexpected EOF"},
		"part of a payload, then reset": {data[:24], reset, reset.Error()},
		"part of a cipher change":       {cipher[:5], io.EOF, "EOF"},
		"a cipher change alone":         {cipher, io.EOF, "EOF"},
		"a handshake record":            {tlsRecordOf(tlsRecordHandshake, 20), io.EOF, "unexpected TLS record type 0x16"},
		"an oversized record":           {tlsRecordOf(tlsRecordAppData, 16636), io.EOF, "TLS record too large: 16636"},
		"an oversized handshake":        {tlsRecordOf(tlsRecordHandshake, 16636), io.EOF, "TLS record too large: 16636"},
	} {
		for _, size := range []int{8, 20, relayBufSize} {
			conn := &FakeTLSConn{Conn: &chunkedConn{data: c.in, end: c.end}}
			n, err := conn.Read(make([]byte, size))
			if n != 0 || err == nil || err.Error() != c.want {
				t.Errorf("%s into %d bytes: read = %d, %v; want 0, %s", name, size, n, err, c.want)
			}
		}
	}
}
