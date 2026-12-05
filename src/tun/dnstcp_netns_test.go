package tun

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/sock"
	"github.com/daniellavrushin/b4/tables"
	"golang.org/x/sys/unix"
)

const (
	dnsTCPNetnsRouterUp  = "192.0.2.1"
	dnsTCPNetnsGateway   = "192.0.2.254"
	dnsTCPNetnsDevice    = "10.9.0.2"
	dnsTCPNetnsResolver  = "203.0.113.53:53"
	dnsTCPNetnsClient    = "10.20.0.2"
	dnsTCPNetnsElsewhere = "198.18.0.53:53"
	dnsTCPNetnsTUN       = "b4tun9"
)

func dnsTCPNetnsPeer(t *testing.T, link, peer, routerAddr, peerAddr string) int {
	t.Helper()
	for _, bin := range []string{"unshare", "nsenter"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s is not installed", bin)
		}
	}
	_ = exec.Command("ip", "link", "del", link).Run()
	netnsIP(t, "link", "add", link, "type", "veth", "peer", "name", peer)
	t.Cleanup(func() { _ = exec.Command("ip", "link", "del", link).Run() })
	netnsIP(t, "addr", "add", routerAddr+"/24", "dev", link)
	netnsIP(t, "link", "set", link, "up")

	cmd := exec.Command("unshare", "-n", "sleep", "600")
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot open a second network namespace: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	pid := cmd.Process.Pid
	self, _ := os.Readlink(dnsTCPNetnsThreadNS())
	deadline := time.Now().Add(3 * time.Second)
	for {
		other, err := os.Readlink(fmt.Sprintf("/proc/%d/ns/net", pid))
		if err == nil && other != self {
			break
		}
		if time.Now().After(deadline) {
			t.Skip("the child never entered its own network namespace")
		}
		time.Sleep(20 * time.Millisecond)
	}
	netnsIP(t, "link", "set", peer, "netns", strconv.Itoa(pid))
	dnsTCPNetnsIn(t, pid, "ip", "link", "set", "lo", "up")
	dnsTCPNetnsIn(t, pid, "ip", "addr", "add", peerAddr+"/24", "dev", peer)
	dnsTCPNetnsIn(t, pid, "ip", "link", "set", peer, "up")
	dnsTCPNetnsIn(t, pid, "ip", "route", "add", "default", "via", routerAddr)
	return pid
}

func dnsTCPNetnsThreadNS() string {
	if _, err := os.Lstat("/proc/thread-self"); err == nil {
		return "/proc/thread-self/ns/net"
	}
	return fmt.Sprintf("/proc/self/task/%d/ns/net", unix.Gettid())
}

func dnsTCPNetnsIn(t *testing.T, pid int, args ...string) {
	t.Helper()
	argv := append([]string{"-t", strconv.Itoa(pid), "-n"}, args...)
	if out, err := exec.Command("nsenter", argv...).CombinedOutput(); err != nil {
		t.Fatalf("nsenter %s: %v (%s)", strings.Join(argv, " "), err, strings.TrimSpace(string(out)))
	}
}

func dnsTCPNetnsOn(t *testing.T, pid int, fn func() error) {
	t.Helper()
	if pid == 0 {
		if err := fn(); err != nil {
			t.Fatal(err)
		}
		return
	}
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		home, err := os.Open(dnsTCPNetnsThreadNS())
		if err != nil {
			done <- err
			return
		}
		defer home.Close()
		target, err := os.Open(fmt.Sprintf("/proc/%d/ns/net", pid))
		if err != nil {
			done <- err
			return
		}
		defer target.Close()
		if err := unix.Setns(int(target.Fd()), unix.CLONE_NEWNET); err != nil {
			done <- err
			return
		}
		err = fn()
		if unix.Setns(int(home.Fd()), unix.CLONE_NEWNET) == nil {
			runtime.UnlockOSThread()
		}
		done <- err
	}()
	if err := <-done; err != nil {
		t.Fatalf("inside the network namespace of %d: %v", pid, err)
	}
}

func dnsTCPNetnsServe(t *testing.T, pid int, addr string, answer func(net.Conn) string) {
	t.Helper()
	var ln net.Listener
	dnsTCPNetnsOn(t, pid, func() error {
		var err error
		ln, err = net.Listen("tcp4", addr)
		return err
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte(answer(c)))
			_ = c.Close()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})
}

func dnsTCPNetnsAsk(t *testing.T, pid int, from, to string, mark int) string {
	t.Helper()
	var reply string
	dnsTCPNetnsOn(t, pid, func() error {
		d := net.Dialer{Timeout: 2 * time.Second}
		if from != "" {
			d.LocalAddr = &net.TCPAddr{IP: net.ParseIP(from)}
		}
		if mark != 0 {
			d.Control = func(_, _ string, c syscall.RawConn) error {
				var serr error
				if err := c.Control(func(fd uintptr) {
					serr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_MARK, mark)
				}); err != nil {
					return err
				}
				return serr
			}
		}
		c, err := d.Dial("tcp4", to)
		if err != nil {
			reply = "error: " + err.Error()
			return nil
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		b, err := io.ReadAll(c)
		reply = string(b)
		if err != nil && reply == "" {
			reply = "error: " + err.Error()
		}
		return nil
	})
	return reply
}

func dnsTCPNetnsRelay(t *testing.T, name string, mark uint) {
	t.Helper()
	f, dev, err := openTUN(name)
	if err != nil {
		t.Skipf("cannot open a TUN device: %v", err)
	}
	if err := os.WriteFile("/proc/sys/net/ipv6/conf/"+dev+"/disable_ipv6", []byte("1"), 0o644); err != nil && !errors.Is(err, os.ErrNotExist) {
		f.Close()
		t.Fatalf("disable IPv6 on %s: %v", dev, err)
	}
	netnsIP(t, "link", "set", dev, "up")
	sender, err := sock.NewSenderWithMark(int(mark) | engine.ReinjectMarkBit)
	if err != nil {
		f.Close()
		t.Fatalf("raw socket for the relay: %v", err)
	}
	e := &Engine{sender: sender}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, tunBufSize)
		for {
			n, err := f.Read(buf)
			if errors.Is(err, os.ErrClosed) {
				return
			}
			if err != nil {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			e.forwardPacket(buf[:n], engine.DirUnknown)
		}
	}()
	t.Cleanup(func() {
		_ = f.Close()
		<-done
		sender.Close()
	})
}

func dnsTCPNetnsBackendWorks(backend string) error {
	if backend == "nftables" {
		defer func() { _, _ = run("nft", "delete", "table", "ip", "b4probe") }()
		for _, args := range [][]string{
			{"add", "table", "ip", "b4probe"},
			{"add", "chain", "ip", "b4probe", "out", "{ type nat hook output priority -100 ; }"},
			{"add", "rule", "ip", "b4probe", "out", "tcp", "dport", "53", "redirect", "to", ":5453"},
		} {
			if _, err := run(append([]string{"nft"}, args...)...); err != nil {
				return err
			}
		}
		return nil
	}
	defer func() {
		_, _ = run(backend, "-t", "nat", "-F", "B4PROBE")
		_, _ = run(backend, "-t", "nat", "-X", "B4PROBE")
	}()
	for _, args := range [][]string{
		{"-t", "nat", "-N", "B4PROBE"},
		{"-t", "nat", "-A", "B4PROBE", "-p", "tcp", "--dport", "53", "-j", "REDIRECT", "--to-ports", "5453"},
	} {
		if _, err := run(append([]string{backend}, args...)...); err != nil {
			return err
		}
	}
	return nil
}

func dnsTCPNetnsConfig(backend string) *config.Config {
	cfg := config.NewConfig()
	cfg.Queue.Mode = "tun"
	cfg.Queue.IPv4Enabled = true
	cfg.Queue.IPv6Enabled = false
	cfg.System.Tables.Engine = backend
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "dns", "dns", true
	set.DNS.Enabled = true
	set.DNS.TargetDNS = "9.9.9.9"
	cfg.Sets = []*config.SetConfig{&set}
	return &cfg
}

func dnsTCPNetnsPortCapture(localOnly bool, ports ...string) func(t *testing.T) {
	return func(t *testing.T) {
		r := &routeManager{
			tunName:      dnsTCPNetnsTUN,
			srcIP:        dnsTCPNetnsRouterUp,
			captureTable: 96,
			quit:         make(chan struct{}),
			mark:         0x8000,
			tcpPorts:     ports,
			tcpLimit:     19,
			udpLimit:     8,
			skipTables:   true,
		}
		r.resolveCaptureMode()
		r.setupNAT()
		t.Cleanup(r.teardownNAT)
		if localOnly {
			r.localOnly = true
			r.removeSNAT()
			r.installNatGuard()
			t.Cleanup(resetCaptureScope)
		}
		(&Engine{routes: r}).configureWorkers(&attributionLog{})
		if err := r.setupPortCapture(""); err != nil {
			t.Fatalf("setupPortCapture: %v", err)
		}
		t.Cleanup(r.teardownPortCapture)
	}
}

func dnsTCPNetnsWholeDefault(t *testing.T) {
	r := &routeManager{
		tunName:    dnsTCPNetnsTUN,
		srcIP:      dnsTCPNetnsRouterUp,
		outIface:   "b4up0",
		outGateway: dnsTCPNetnsGateway,
		routeTable: 97,
		mark:       0x8000,
		skipTables: true,
		quit:       make(chan struct{}),
	}
	r.setupNAT()
	t.Cleanup(r.teardownNAT)
	t.Cleanup(func() {
		r.removeClientBypass()
		r.removeQueueBypass()
		r.removeReinjectLocalRule()
		r.removeBypassGuards()
		r.delFwmarkRule(reinjectMarkMatch(), "97")
		_ = exec.Command("ip", "route", "flush", "table", "97").Run()
		_ = exec.Command("ip", "route", "replace", "default", "via", dnsTCPNetnsGateway, "dev", "b4up0").Run()
	})
	(&Engine{routes: r}).configureWorkers(&attributionLog{})
	if err := r.setupDefaultCapture(""); err != nil {
		t.Fatalf("setupDefaultCapture: %v", err)
	}
	if !r.clientBypassOK.Load() {
		t.Skip("this ip does not accept suppress_prefixlength")
	}
}

func TestNetnsTUNModeRedirectsDNSOverTCPToTheListener(t *testing.T) {
	tunNetnsRequire(t)
	resetCaptureScope()
	netnsIP(t, "link", "set", "lo", "up")
	device := dnsTCPNetnsPeer(t, "b4lan0", "b4lanp", "10.9.0.1", dnsTCPNetnsDevice)
	gateway := dnsTCPNetnsPeer(t, "b4up0", "b4upp", dnsTCPNetnsRouterUp, dnsTCPNetnsGateway)
	for _, path := range []string{"ip_forward", "conf/all/rp_filter", "conf/default/rp_filter", "conf/b4lan0/rp_filter", "conf/b4up0/rp_filter"} {
		value := "0"
		if path == "ip_forward" {
			value = "1"
		}
		if err := os.WriteFile("/proc/sys/net/ipv4/"+path, []byte(value), 0o644); err != nil {
			t.Fatalf("set %s: %v", path, err)
		}
	}
	resolverIP, _, _ := strings.Cut(dnsTCPNetnsResolver, ":")
	dnsTCPNetnsIn(t, gateway, "ip", "addr", "add", resolverIP+"/32", "dev", "lo")
	dnsTCPNetnsIn(t, gateway, "ip", "addr", "add", dnsTCPNetnsClient+"/32", "dev", "lo")
	netnsIP(t, "route", "replace", "default", "via", dnsTCPNetnsGateway, "dev", "b4up0")

	dnsTCPNetnsServe(t, gateway, dnsTCPNetnsResolver, func(net.Conn) string { return "resolver" })
	dnsTCPNetnsServe(t, 0, "0.0.0.0:5453", func(c net.Conn) string {
		return "b4 " + c.RemoteAddr().(*net.TCPAddr).IP.String()
	})
	dnsTCPNetnsRelay(t, dnsTCPNetnsTUN, 0x8000)

	if got := dnsTCPNetnsAsk(t, device, "", dnsTCPNetnsResolver, 0); got != "resolver" {
		t.Fatalf("before b4 changes anything a device's query to its resolver reads %q, want \"resolver\": the namespaces of this test do not route", got)
	}

	tables.SetDNSTCPListenerReady(true, false)
	t.Cleanup(func() { tables.SetDNSTCPListenerReady(false, false) })

	for _, backend := range []string{"iptables", "iptables-legacy", "nftables"} {
		t.Run(backend, func(t *testing.T) {
			if err := dnsTCPNetnsBackendWorks(backend); err != nil {
				t.Skipf("%s cannot redirect in this namespace: %v", backend, err)
			}
			cfg := dnsTCPNetnsConfig(backend)
			off := dnsTCPNetnsConfig(backend)
			off.System.DNS.TCPDisabled = true
			for _, mode := range []struct {
				name      string
				setup     func(*testing.T)
				localOnly bool
			}{
				{"port capture of 443", dnsTCPNetnsPortCapture(false, "443"), false},
				{"port capture of 443 and 53", dnsTCPNetnsPortCapture(false, "443", "53"), false},
				{"whole default route", dnsTCPNetnsWholeDefault, false},
				{"port capture of 443, this device's own traffic only", dnsTCPNetnsPortCapture(true, "443"), true},
				{"port capture of 443 and 53, this device's own traffic only", dnsTCPNetnsPortCapture(true, "443", "53"), true},
			} {
				for _, prio := range []int{0, 200} {
					t.Run(fmt.Sprintf("%s, local table at %d", mode.name, prio), func(t *testing.T) {
						netnsMoveLocalRule(t, prio)
						mode.setup(t)
						t.Cleanup(func() {
							if err := tables.RefreshTUNFirewall(off); err != nil {
								t.Errorf("refresh with DNS over TCP off: %v", err)
							}
						})
						if err := tables.RefreshTUNFirewall(cfg); err != nil {
							t.Fatalf("refresh: %v", err)
						}

						if mode.localOnly {
							if got := dnsTCPNetnsAsk(t, device, "", dnsTCPNetnsResolver, 0); got != "resolver" {
								t.Errorf("a device's DNS over TCP query to its resolver reads %q, want \"resolver\": while TUN captures only this router's own connections, a device's TCP DNS stays with its resolver, as its UDP DNS does", got)
							}
						} else {
							if got, want := dnsTCPNetnsAsk(t, device, "", dnsTCPNetnsResolver, 0), "b4 "+dnsTCPNetnsDevice; got != want {
								t.Errorf("a device's DNS over TCP query to its resolver reads %q, want %q: b4's listener answers it and sees the device's own address", got, want)
							}
							if got, want := dnsTCPNetnsAsk(t, gateway, dnsTCPNetnsClient, dnsTCPNetnsElsewhere, 0), "b4 "+dnsTCPNetnsClient; got != want {
								t.Errorf("a query from a client this router reaches only by its default route reads %q, want %q", got, want)
							}
						}
						if got := dnsTCPNetnsAsk(t, 0, "", dnsTCPNetnsResolver, 0); !strings.HasPrefix(got, "b4 ") {
							t.Errorf("this router's own DNS over TCP query reads %q, want b4's listener", got)
						}
						if got := dnsTCPNetnsAsk(t, 0, "", dnsTCPNetnsResolver, int(cfg.MainInjectedMark())); got != "resolver" {
							t.Errorf("b4's own query with mark 0x%x reads %q, want the real resolver: the redirect must not loop b4's upstream query back to itself", cfg.MainInjectedMark(), got)
						}
					})
				}
			}
		})
	}
}
