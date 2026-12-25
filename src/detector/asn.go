package detector

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/asnorigin"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/netprobe"
)

type asnInfo struct {
	ASN     string
	Org     string
	Country string
}

const asnOrgRetry = time.Minute

var (
	asnCache    = make(map[string]asnInfo)
	asnOrgTried = make(map[string]time.Time)
	asnCacheMu  sync.Mutex
)

func cymruTXT(ctx context.Context, mark uint, name string) ([]string, error) {
	client := netprobe.HTTPClient(int(mark), 5*time.Second)
	defer client.CloseIdleConnections()
	query := dns.BuildQuery(name, 0, 16)
	var lastErr error
	for _, srv := range Lists().CymruDoHServers {
		qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		body, err := dns.ResolveDoH(qctx, client, srv, query)
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		txts := dns.ParseResponseTXT(body)
		if len(txts) == 0 {
			lastErr = fmt.Errorf("no TXT answer")
			continue
		}
		return txts, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no Cymru DoH server configured")
	}
	return nil, lastErr
}

func lookupASN(ctx context.Context, mark uint, ipStr string) asnInfo {
	ip := net.ParseIP(ipStr)
	if ip == nil || isFakeRange(ipStr) {
		return asnInfo{}
	}
	asnCacheMu.Lock()
	info, cached := asnCache[ipStr]
	tried := asnOrgTried[ipStr]
	asnCacheMu.Unlock()
	if cached && (info.Org != "" || time.Since(tried) < asnOrgRetry) {
		return info
	}

	if !cached {
		if origins, err := cymruTXT(ctx, mark, asnorigin.CymruName(ip)); err == nil {
			info.ASN, info.Country = asnorigin.Pick(origins)
		}
	}
	if info.ASN == "" {
		return info
	}
	if desc, err := cymruTXT(ctx, mark, "AS"+info.ASN+".asn.cymru.com"); err == nil {
		fields := strings.Split(desc[0], "|")
		if len(fields) >= 5 {
			info.Org = strings.TrimSpace(fields[4])
		}
	}
	asnCacheMu.Lock()
	defer asnCacheMu.Unlock()
	if prev := asnCache[ipStr]; prev.Org != "" {
		return prev
	}
	asnCache[ipStr] = info
	if info.Org == "" {
		asnOrgTried[ipStr] = time.Now()
	} else {
		delete(asnOrgTried, ipStr)
	}
	return info
}

func knownResolverOrg(org string) bool {
	low := strings.ToLower(org)
	for _, token := range Lists().KnownResolverNames {
		if token != "" && strings.Contains(low, strings.ToLower(token)) {
			return true
		}
	}
	return false
}
