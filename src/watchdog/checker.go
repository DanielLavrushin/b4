package watchdog

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/netprobe"
	"github.com/daniellavrushin/b4/utils"
)

func checkDomain(parent context.Context, input, network string, mark uint, timeout time.Duration) CheckResult {
	return guardedCheck(parent, input, network, mark, timeout, newDialGuard(nil))
}

func checkedURL(input string) string {
	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		return input
	}
	return "https://" + input + "/"
}

func guardedCheck(parent context.Context, input, network string, mark uint, timeout time.Duration, guard *dialGuard) (res CheckResult) {
	checkURL := checkedURL(input)
	port := utils.URLPort(checkURL)
	defer func() { res.port = uint16(port) }()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	roots, verify := netprobe.TLSRoots()
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			RootCAs:            roots,
			InsecureSkipVerify: !verify,
		},
		ResponseHeaderTimeout: timeout,
		IdleConnTimeout:       timeout,
		DialContext:           guard.dialContext(mark, timeout, network),
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 0 && netprobe.IsBlockPageRedirectFrom(via[len(via)-1].URL, req.URL) {
				return fmt.Errorf("ISP block page (redirect to %s)", req.URL.String())
			}
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			if refusal := guard.reservedLiteral(req.URL.Hostname()); refusal != nil {
				guard.refuse(refusal)
				return refusal
			}
			guard.nextHop()
			port = utils.URLPort(req.URL.String())
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, "GET", checkURL, nil)
	if err != nil {
		return CheckResult{Error: err.Error(), Verdict: netprobe.DomainError}
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36")

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		if refused := guard.refusal(); refused != nil {
			return CheckResult{Error: refused.Error(), Verdict: netprobe.DomainError, Unusable: true}
		}
		var unhandled *ErrUnhandledFamily
		if errors.As(err, &unhandled) {
			return CheckResult{Error: unhandled.Error(), Verdict: netprobe.DomainError, Unusable: true}
		}
		status, detail := netprobe.ClassifyTLSError(err)
		return CheckResult{Error: detail, Verdict: status}
	}
	defer resp.Body.Close()

	if resp.StatusCode == 451 {
		return CheckResult{Error: "ISP block page (HTTP 451)", Verdict: netprobe.DomainISPPage}
	}

	buf := make([]byte, 16*1024)
	headBuf := make([]byte, 0, 4*1024)
	var bytesRead int64
	maxRead := int64(16 * 1024)

	for bytesRead < maxRead {
		select {
		case <-ctx.Done():
			goto evaluate
		default:
		}

		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			bytesRead += int64(n)
			if len(headBuf) < 4*1024 {
				headBuf = append(headBuf, buf[:n]...)
				if len(headBuf) > 4*1024 {
					headBuf = headBuf[:4*1024]
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			status, _ := netprobe.ClassifyTLSErrorStaged(readErr, netprobe.StageRead, int(bytesRead))
			return CheckResult{Error: fmt.Sprintf("read error after %d bytes: %v", bytesRead, readErr), Verdict: status}
		}
	}

evaluate:
	duration := time.Since(start)
	speed := float64(0)
	if duration.Seconds() > 0 {
		speed = float64(bytesRead) / duration.Seconds()
	}

	if blockErr := netprobe.DetectBlockPageBody(headBuf); blockErr != "" {
		return CheckResult{Error: blockErr, Verdict: netprobe.DomainISPPage}
	}

	if bytesRead < 1024 {
		return CheckResult{Error: fmt.Sprintf("insufficient data: %d bytes", bytesRead), Verdict: netprobe.DomainError}
	}

	return CheckResult{
		OK:        true,
		Speed:     speed,
		BytesRead: bytesRead,
	}
}

func checkAllConcurrently(ctx context.Context, domains []string, network string, mark uint, timeout time.Duration) map[string]CheckResult {
	results := make(map[string]CheckResult, len(domains))
	type result struct {
		domain string
		check  CheckResult
	}
	ch := make(chan result, len(domains))

	for _, d := range domains {
		go func(domain string) {
			r := checkDomain(ctx, domain, network, mark, timeout)
			ch <- result{domain: domain, check: r}
		}(d)
	}

	for range domains {
		r := <-ch
		results[r.domain] = r.check
	}

	log.Tracef("[WATCHDOG] checked %d domains concurrently", len(domains))
	return results
}
