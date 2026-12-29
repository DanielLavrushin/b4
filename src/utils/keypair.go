package utils

import (
	"crypto/tls"
	"os"
	"sync"

	"github.com/daniellavrushin/b4/log"
)

type KeyPairFiles struct {
	certPath string
	keyPath  string

	mu   sync.Mutex
	seen [2]os.FileInfo
	pair *tls.Certificate
}

func LoadKeyPairFiles(certPath, keyPath string) (*KeyPairFiles, error) {
	k := &KeyPairFiles{certPath: certPath, keyPath: keyPath}
	found, err := k.stat()
	if err != nil {
		return nil, err
	}
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, err
	}
	k.seen, k.pair = found, &pair
	return k, nil
}

func (k *KeyPairFiles) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	found, err := k.stat()
	if err != nil || unchanged(found[0], k.seen[0]) && unchanged(found[1], k.seen[1]) {
		return k.pair, nil
	}
	k.seen = found
	pair, err := tls.LoadX509KeyPair(k.certPath, k.keyPath)
	if err != nil {
		log.Warnf("TLS certificate %s changed but does not load, the previous one stays in use: %v", k.certPath, err)
		return k.pair, nil
	}
	k.pair = &pair
	log.Infof("TLS certificate %s changed and was loaded again", k.certPath)
	return k.pair, nil
}

func (k *KeyPairFiles) stat() (found [2]os.FileInfo, err error) {
	if found[0], err = os.Stat(k.certPath); err == nil {
		found[1], err = os.Stat(k.keyPath)
	}
	return found, err
}

func unchanged(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
