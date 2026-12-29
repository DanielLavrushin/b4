package ddns

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/netprobe"
)

const (
	StateOff        = "off"
	StateIncomplete = "incomplete"
	StatePending    = "pending"
	StateOK         = "ok"
	StateRejected   = "rejected"
	StateFailed     = "failed"

	refreshInterval = 5 * time.Minute
	retryInterval   = time.Minute
	requestTimeout  = 20 * time.Second
	maxAnswerBytes  = 1024
)

type Status struct {
	State     string `json:"state"`
	Host      string `json:"host,omitempty"`
	Address   string `json:"address,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Error     string `json:"error,omitempty"`

	Certificate CertificateStatus `json:"certificate"`
}

var (
	duckDNSURL  = "https://www.duckdns.org/update"
	errRejected = errors.New("DuckDNS rejected the subdomain or the token")

	kick = make(chan struct{}, 1)

	mu                 sync.Mutex
	current            = Status{State: StateOff}
	currentCertificate = CertificateStatus{State: StateOff}
)

func CurrentStatus() Status {
	mu.Lock()
	defer mu.Unlock()
	st := current
	st.Certificate = currentCertificate
	return st
}

func publish(st Status) {
	mu.Lock()
	defer mu.Unlock()
	current = st
}

func Kick() {
	select {
	case kick <- struct{}{}:
	default:
	}
}

func Start(ctx context.Context, getCfg func() *config.Config) {
	u := &updater{
		client: netprobe.HTTPClient(int(config.SelfDialMark), requestTimeout),
		dir:    filepath.Join(filepath.Dir(getCfg().ConfigPath), certificateDirName),
	}
	go u.run(ctx, getCfg)
}

type updater struct {
	client   *http.Client
	dir      string
	cfg      config.DDNSConfig
	next     time.Time
	certNext time.Time
}

func (u *updater) run(ctx context.Context, getCfg func() *config.Config) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-kick:
		case <-timer.C:
		}
		wait := u.stepUntilChanged(ctx, getCfg)
		timer.Stop()
		if wait > 0 {
			timer.Reset(wait)
		}
	}
}

func (u *updater) stepUntilChanged(ctx context.Context, getCfg func() *config.Config) time.Duration {
	cfg := getCfg().System.DDNS
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	finished := make(chan time.Duration, 1)
	go func() { finished <- u.step(ctx, cfg) }()
	changed := false
	for {
		select {
		case wait := <-finished:
			if changed {
				Kick()
			}
			return wait
		case <-kick:
			if getCfg().System.DDNS != cfg {
				changed = true
				cancel()
			}
		}
	}
}

func (u *updater) step(ctx context.Context, cfg config.DDNSConfig) time.Duration {
	changed := cfg != u.cfg
	u.cfg = cfg
	if changed {
		u.loadCertificate(cfg)
	}
	wait := u.updateAddress(ctx, cfg, changed)
	if renewal := u.renewCertificate(ctx, cfg); renewal > 0 && renewal < wait {
		return renewal
	}
	return wait
}

func (u *updater) updateAddress(ctx context.Context, cfg config.DDNSConfig, changed bool) time.Duration {
	if !cfg.Enabled {
		publish(Status{State: StateOff})
		return 0
	}
	if cfg.Domain == "" || cfg.Token == "" {
		publish(Status{State: StateIncomplete})
		return 0
	}
	if changed {
		u.next = time.Time{}
		publish(Status{State: StatePending, Host: cfg.Host()})
	}
	if wait := time.Until(u.next); wait > 0 {
		return wait
	}

	address, err := updateDuckDNS(ctx, u.client, cfg)
	if ctx.Err() != nil {
		return 0
	}
	before := CurrentStatus()
	after := Status{State: StateOK, Host: cfg.Host(), Address: address, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
	wait := refreshInterval
	switch {
	case errors.Is(err, errRejected):
		after = Status{State: StateRejected, Host: cfg.Host()}
	case err != nil:
		after = before
		after.State, after.Error = StateFailed, err.Error()
		wait = retryInterval
	}
	publish(after)
	logChange(before, after)
	u.next = time.Now().Add(wait)
	return wait
}

func logChange(before, after Status) {
	switch {
	case after.State == StateOK && before.State != StateOK:
		log.Infof("[DDNS] DuckDNS accepted the update")
	case after.State == StateOK && before.Address != after.Address:
		log.Infof("[DDNS] the public address changed and DuckDNS has the new one")
	case after.State == StateRejected && before.State != StateRejected:
		log.Warnf("[DDNS] %v", errRejected)
	case after.State == StateFailed && before.Error != after.Error:
		log.Warnf("[DDNS] update failed, next attempt in %v: %s", retryInterval, after.Error)
	}
}

func updateDuckDNS(ctx context.Context, client *http.Client, cfg config.DDNSConfig) (string, error) {
	return askDuckDNS(ctx, client, cfg, url.Values{"verbose": {"true"}})
}

func askDuckDNS(ctx context.Context, client *http.Client, cfg config.DDNSConfig, query url.Values) (string, error) {
	query.Set("domains", cfg.Domain)
	query.Set("token", cfg.Token)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, duckDNSURL+"?"+query.Encode(), nil)
	if err != nil {
		return "", withoutURL(err)
	}
	req.Header.Set("User-Agent", "b4")
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return "", withoutURL(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("DuckDNS answered with HTTP status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes))
	if err != nil {
		return "", withoutURL(err)
	}
	return parseDuckDNSAnswer(string(body))
}

func parseDuckDNSAnswer(body string) (string, error) {
	lines := strings.Split(body, "\n")
	switch strings.TrimSpace(lines[0]) {
	case "OK":
	case "KO":
		return "", errRejected
	default:
		return "", errors.New("the answer did not come from DuckDNS")
	}
	if len(lines) > 1 {
		if ip, err := netip.ParseAddr(strings.TrimSpace(lines[1])); err == nil {
			return ip.String(), nil
		}
	}
	return "", nil
}

func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
