package log

import (
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const connectionTimestampLayout = "2006/01/02 15:04:05.000000"

const connectionRingSize = 500

type ConnectionHub struct {
	lineHub
}

var (
	connectionHub     *ConnectionHub
	connectionHubOnce sync.Once
)

func GetConnectionHub() *ConnectionHub {
	connectionHubOnce.Do(func() {
		connectionHub = &ConnectionHub{lineHub{ring: make([]string, connectionRingSize)}}
	})
	return connectionHub
}

func LogConnection(protocol, sniSet, domain, srcIP string, srcPort uint16, ipSet, dstIP string, dstPort uint16, srcMac, tlsVersion, metadata string) {
	source := net.JoinHostPort(srcIP, strconv.Itoa(int(srcPort)))
	destination := net.JoinHostPort(dstIP, strconv.Itoa(int(dstPort)))
	emitConnection(true, protocol, sniSet, domain, source, ipSet, destination, srcMac, tlsVersion, metadata)
}

func LogInfoConnection(protocol, sniSet, domain, srcIP string, srcPort uint16, ipSet, dstIP string, dstPort uint16, srcMac, tlsVersion, metadata string) {
	source := net.JoinHostPort(srcIP, strconv.Itoa(int(srcPort)))
	destination := net.JoinHostPort(dstIP, strconv.Itoa(int(dstPort)))
	emitConnection(ConfiguredLevel() >= LevelInfo, protocol, sniSet, domain, source, ipSet, destination, srcMac, tlsVersion, metadata)
}

func LogConnectionStr(protocol, sniSet, domain, source, ipSet, destination, srcMac, tlsVersion, metadata string) {
	emitConnection(true, protocol, sniSet, domain, source, ipSet, destination, srcMac, tlsVersion, metadata)
}

func connectionLine(at time.Time, protocol, sniSet, domain, source, ipSet, destination, srcMac, tlsVersion, metadata string) string {
	var buf [256]byte
	line := at.AppendFormat(buf[:0], connectionTimestampLayout)
	for _, field := range [...]string{protocol, sniSet, domain, source, ipSet, destination, srcMac, tlsVersion} {
		line = append(line, ',')
		line = append(line, field...)
	}
	if metadata != "" {
		line = append(line, ',')
		line = append(line, metadata...)
	}
	return string(line)
}

func formatConnectionHuman(protocol, sniSet, domain, source, ipSet, destination, srcMac, tlsVersion, metadata string) string {
	var b strings.Builder
	b.Grow(96)
	if protocol == "" {
		protocol = "?"
	}
	b.WriteString(protocol)
	b.WriteByte(' ')
	b.WriteString(source)
	b.WriteString(" → ")
	b.WriteString(destination)
	if domain != "" {
		b.WriteByte(' ')
		b.WriteString(domain)
	}
	if tlsVersion != "" {
		b.WriteString(" tls=")
		b.WriteString(tlsVersion)
	}
	if sniSet != "" {
		b.WriteString(" sni-set=")
		b.WriteString(sniSet)
	}
	if ipSet != "" {
		b.WriteString(" ip-set=")
		b.WriteString(ipSet)
	}
	if srcMac != "" {
		b.WriteString(" mac=")
		b.WriteString(srcMac)
	}
	if metadata != "" {
		b.WriteString(" [")
		b.WriteString(metadata)
		b.WriteByte(']')
	}
	return b.String()
}

func sanitizeConnField(s string) string {
	return strings.Map(func(r rune) rune {
		if r == ',' || r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

func emitConnection(feed bool, protocol, sniSet, domain, source, ipSet, destination, srcMac, tlsVersion, metadata string) {
	sniSet = sanitizeConnField(sniSet)
	domain = sanitizeConnField(domain)
	ipSet = sanitizeConnField(ipSet)
	srcMac = sanitizeConnField(srcMac)
	metadata = sanitizeConnField(metadata)
	if feed {
		GetConnectionHub().Broadcast(connectionLine(time.Now(), protocol, sniSet, domain, source, ipSet, destination, srcMac, tlsVersion, metadata))
	}

	if Level(CurLevel.Load()) >= LevelInfo {
		Infof("%s", formatConnectionHuman(protocol, sniSet, domain, source, ipSet, destination, srcMac, tlsVersion, metadata))
	}
}

func FormatHostPort(ip string, port uint16) string {
	return net.JoinHostPort(ip, strconv.Itoa(int(port)))
}
