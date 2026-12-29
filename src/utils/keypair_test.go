package utils

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeKeyPair(t *testing.T, certPath, keyPath, name string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for path, block := range map[string]*pem.Block{
		certPath: {Type: "CERTIFICATE", Bytes: der},
		keyPath:  {Type: "PRIVATE KEY", Bytes: keyDER},
	} {
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func servedName(t *testing.T, k *KeyPairFiles) string {
	t.Helper()
	pair, err := k.GetCertificate(nil)
	if err != nil || pair == nil {
		t.Fatalf("no certificate: %v", err)
	}
	return pair.Leaf.Subject.CommonName
}

func TestARenewedCertificateIsServedWithoutARestart(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	writeKeyPair(t, certPath, keyPath, "old")
	k, err := LoadKeyPairFiles(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := servedName(t, k); got != "old" {
		t.Fatalf("served %q", got)
	}

	nextCert, nextKey := filepath.Join(dir, "next.crt"), filepath.Join(dir, "next.key")
	writeKeyPair(t, nextCert, nextKey, "renewed")
	if err := os.Rename(nextCert, certPath); err != nil {
		t.Fatal(err)
	}
	if got := servedName(t, k); got != "old" {
		t.Fatalf("served %q while the new key was not there yet", got)
	}
	if err := os.Rename(nextKey, keyPath); err != nil {
		t.Fatal(err)
	}
	if got := servedName(t, k); got != "renewed" {
		t.Fatalf("served %q after both files were replaced", got)
	}

	if err := os.Remove(certPath); err != nil {
		t.Fatal(err)
	}
	if got := servedName(t, k); got != "renewed" {
		t.Fatalf("served %q after the file was deleted", got)
	}
}
