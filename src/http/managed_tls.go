package http

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	stdhttp "net/http"
	"strings"
	"time"

	"github.com/daniellavrushin/b4/netprobe"
	"github.com/daniellavrushin/b4/utils"
	"golang.org/x/sys/unix"
)

const (
	sniffTimeout       = 5 * time.Second
	tlsHandshakeRecord = 0x16
)

type certificateSource func() (string, *tls.Certificate)

func webCertificate(managed certificateSource, own *utils.KeyPairFiles) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		host, cert := managed()
		if cert != nil && (own == nil || strings.EqualFold(hello.ServerName, host)) {
			return cert, nil
		}
		if own == nil {
			return nil, errors.New("no certificate")
		}
		return own.GetCertificate(hello)
	}
}

type accepted struct {
	conn net.Conn
	err  error
}

type sniffListener struct {
	net.Listener
	managed certificateSource
	tls     *tls.Config
	ready   chan accepted
	ctx     context.Context
	cancel  context.CancelFunc
}

func newSniffListener(ln net.Listener, managed certificateSource) *sniffListener {
	ctx, cancel := context.WithCancel(context.Background())
	l := &sniffListener{
		Listener: ln,
		managed:  managed,
		tls:      &tls.Config{GetCertificate: webCertificate(managed, nil), NextProtos: []string{"http/1.1"}},
		ready:    make(chan accepted),
		ctx:      ctx,
		cancel:   cancel,
	}
	go l.acceptLoop()
	return l
}

func (l *sniffListener) Accept() (net.Conn, error) {
	select {
	case <-l.ctx.Done():
		return nil, net.ErrClosed
	case a := <-l.ready:
		return a.conn, a.err
	}
}

func (l *sniffListener) Close() error {
	l.cancel()
	return l.Listener.Close()
}

func (l *sniffListener) acceptLoop() {
	for l.ctx.Err() == nil {
		conn, err := l.Listener.Accept()
		if _, cert := l.managed(); err == nil && cert != nil {
			go l.sniff(conn)
			continue
		}
		l.deliver(conn, err)
	}
}

func (l *sniffListener) deliver(conn net.Conn, err error) {
	select {
	case l.ready <- accepted{conn, err}:
	case <-l.ctx.Done():
		if conn != nil {
			conn.Close()
		}
	}
}

func (l *sniffListener) sniff(conn net.Conn) {
	stop := context.AfterFunc(l.ctx, func() { conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(sniffTimeout))
	first, err := peekByte(conn)
	_ = conn.SetReadDeadline(time.Time{})
	if !stop() || err != nil {
		conn.Close()
		return
	}
	if first == tlsHandshakeRecord {
		conn = tls.Server(conn, l.tls)
	}
	l.deliver(conn, nil)
}

func peekByte(conn net.Conn) (byte, error) {
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		return 0, errors.New("not a TCP connection")
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return 0, err
	}
	var (
		buf     [1]byte
		n       int
		peekErr error
	)
	err = raw.Read(func(fd uintptr) bool {
		n, _, peekErr = unix.Recvfrom(int(fd), buf[:], unix.MSG_PEEK)
		return peekErr != unix.EAGAIN
	})
	if err == nil {
		err = peekErr
	}
	if err == nil && n == 0 {
		err = net.ErrClosed
	}
	return buf[0], err
}

func redirectToManagedTLS(managed certificateSource, next stdhttp.Handler) stdhttp.Handler {
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if target := managedTLSURL(managed, r); target != "" {
			stdhttp.Redirect(w, r, target, stdhttp.StatusTemporaryRedirect)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func managedTLSURL(managed certificateSource, r *stdhttp.Request) string {
	host, cert := managed()
	if cert == nil || requestScheme(r) != "http" || strings.HasPrefix(r.URL.Path, "/api/") ||
		(r.Method != stdhttp.MethodGet && r.Method != stdhttp.MethodHead) {
		return ""
	}
	name, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		name, port = r.Host, "80"
	}
	if !strings.EqualFold(name, host) || !netprobe.PublicAddress(net.ParseIP(clientIP(r))) {
		return ""
	}
	return "https://" + net.JoinHostPort(host, port) + r.URL.RequestURI()
}
