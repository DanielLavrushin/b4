package ddns

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/utils"
	"golang.org/x/crypto/acme"
)

const (
	certificateDirName = ".ddns"
	accountKeyName     = "account.key"

	issueTimeout = 5 * time.Minute
	issueRetry   = time.Hour
)

var (
	acmeDirectoryURL = acme.LetsEncryptURL
	txtPropagation   = 10 * time.Second

	active atomic.Pointer[hostCertificate]
)

type CertificateStatus struct {
	State     string `json:"state"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Error     string `json:"error,omitempty"`
}

type hostCertificate struct {
	host string
	pair tls.Certificate
}

func Certificate() (string, *tls.Certificate) {
	if held := active.Load(); held != nil {
		return held.host, &held.pair
	}
	return "", nil
}

func publishCertificate(st CertificateStatus) {
	mu.Lock()
	defer mu.Unlock()
	currentCertificate = st
}

func wantsCertificate(cfg config.DDNSConfig) bool {
	return cfg.Enabled && cfg.Certificate && cfg.Domain != "" && cfg.Token != ""
}

func (u *updater) certificatePath(cfg config.DDNSConfig) string {
	return filepath.Join(u.dir, cfg.Host()+".pem")
}

func (u *updater) loadCertificate(cfg config.DDNSConfig) {
	u.certNext = time.Time{}
	active.Store(nil)
	if !wantsCertificate(cfg) {
		publishCertificate(CertificateStatus{State: StateOff})
		return
	}
	publishCertificate(CertificateStatus{State: StatePending})
	bundle, err := os.ReadFile(u.certificatePath(cfg))
	if err == nil {
		err = useCertificate(cfg.Host(), bundle)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Warnf("[DDNS] the stored certificate does not load, a new one will be requested: %s", withoutHost(err, cfg))
	}
}

func useCertificate(host string, bundle []byte) error {
	pair, err := tls.X509KeyPair(bundle, bundle)
	if err != nil {
		return err
	}
	active.Store(&hostCertificate{host: host, pair: pair})
	publishCertificate(CertificateStatus{State: StateOK, ExpiresAt: pair.Leaf.NotAfter.UTC().Format(time.RFC3339)})
	return nil
}

func renewalTime(leaf *x509.Certificate) time.Time {
	return leaf.NotAfter.Add(-leaf.NotAfter.Sub(leaf.NotBefore) / 3)
}

func (u *updater) renewCertificate(ctx context.Context, cfg config.DDNSConfig) time.Duration {
	if !wantsCertificate(cfg) {
		return 0
	}
	if _, held := Certificate(); held != nil {
		if wait := time.Until(renewalTime(held.Leaf)); wait > 0 {
			return wait
		}
	}
	if wait := time.Until(u.certNext); wait > 0 {
		return wait
	}
	if CurrentStatus().State != StateOK {
		return 0
	}

	bundle, err := u.issueCertificate(ctx, cfg)
	if ctx.Err() != nil {
		return 0
	}
	if err == nil {
		err = useCertificate(cfg.Host(), bundle)
	}
	u.certNext = time.Now().Add(issueRetry)
	if err != nil {
		st := CurrentStatus().Certificate
		st.State, st.Error = StateFailed, withoutURL(err).Error()
		publishCertificate(st)
		log.Warnf("[DDNS] no certificate, next attempt in %v: %s", issueRetry, withoutHost(err, cfg))
		return issueRetry
	}
	log.Infof("[DDNS] Let's Encrypt issued a certificate, valid until %s", CurrentStatus().Certificate.ExpiresAt)
	if err := utils.WriteFileAtomic(u.certificatePath(cfg), bundle, 0600); err != nil {
		log.Warnf("[DDNS] the certificate is not saved and will be requested again after a restart: %s", withoutHost(err, cfg))
	}
	return 0
}

func withoutHost(err error, cfg config.DDNSConfig) string {
	return strings.ReplaceAll(withoutURL(err).Error(), cfg.Host(), "the DNS name")
}

func (u *updater) issueCertificate(ctx context.Context, cfg config.DDNSConfig) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, issueTimeout)
	defer cancel()
	defer u.client.CloseIdleConnections()

	accountKey, err := u.accountKey()
	if err != nil {
		return nil, err
	}
	ca := &acme.Client{Key: accountKey, HTTPClient: u.client, DirectoryURL: acmeDirectoryURL, UserAgent: "b4"}
	if _, err := ca.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, err
	}
	order, err := ca.AuthorizeOrder(ctx, acme.DomainIDs(cfg.Host()))
	if err != nil {
		return nil, err
	}
	for _, authzURL := range order.AuthzURLs {
		if err := proveControl(ctx, ca, u.client, cfg, authzURL); err != nil {
			return nil, err
		}
	}
	if order, err = ca.WaitOrder(ctx, order.URI); err != nil {
		return nil, err
	}

	key, keyPEM, err := newKey()
	if err != nil {
		return nil, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{cfg.Host()}}, key)
	if err != nil {
		return nil, err
	}
	chain, _, err := ca.CreateOrderCert(ctx, order.FinalizeURL, csr, true)
	if err != nil {
		return nil, err
	}
	bundle := keyPEM
	for _, der := range chain {
		bundle = append(bundle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	return bundle, nil
}

func proveControl(ctx context.Context, ca *acme.Client, client *http.Client, cfg config.DDNSConfig, authzURL string) error {
	authz, err := ca.GetAuthorization(ctx, authzURL)
	if err != nil || authz.Status == acme.StatusValid {
		return err
	}
	var challenge *acme.Challenge
	for _, offered := range authz.Challenges {
		if offered.Type == "dns-01" {
			challenge = offered
		}
	}
	if challenge == nil {
		return errors.New("the certificate authority offers no DNS check for this name")
	}
	record, err := ca.DNS01ChallengeRecord(challenge.Token)
	if err != nil {
		return err
	}

	defer func() {
		clearCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
		defer cancel()
		_, _ = askDuckDNS(clearCtx, client, cfg, url.Values{"txt": {record}, "clear": {"true"}})
	}()
	if _, err := askDuckDNS(ctx, client, cfg, url.Values{"txt": {record}}); err != nil {
		return fmt.Errorf("the TXT record was not set at DuckDNS: %w", withoutURL(err))
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(txtPropagation):
	}
	if _, err := ca.Accept(ctx, challenge); err != nil {
		return err
	}
	_, err = ca.WaitAuthorization(ctx, authz.URI)
	return err
}

func (u *updater) accountKey() (crypto.Signer, error) {
	path := filepath.Join(u.dir, accountKeyName)
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if block, _ := pem.Decode(raw); block != nil {
		if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			if key, ok := parsed.(crypto.Signer); ok {
				return key, nil
			}
		}
	}
	key, keyPEM, err := newKey()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(u.dir, 0700); err != nil {
		return nil, err
	}
	return key, utils.WriteFileAtomic(path, keyPEM, 0600)
}

func newKey() (crypto.Signer, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}
