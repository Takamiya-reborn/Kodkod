package cert

import (
	"os"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"path/filepath"
	"math/big"
	"net"
	"sync"
	"time"
)

// Service CA证书服务(纯内存, 零文件)
type Service struct {
	mu         sync.Mutex
	caCert     *x509.Certificate
	caKey      *rsa.PrivateKey
	serverPool sync.Map
}

// Start 加载(LOCALAPPDATA)或生成CA
func (s *Service) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	caDir := AppDataCertDir()
	os.MkdirAll(caDir, 0755)
	if ca, key, err := LoadCA(
		filepath.Join(caDir, "kodkod.crt"),
		filepath.Join(caDir, "kodkod.key")); err == nil {
		s.caCert, s.caKey = ca, key
		return nil
	}
	notBefore := time.Now().AddDate(0, 0, -1)
	notAfter := time.Now().AddDate(10, 0, 0)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	template := &x509.Certificate{
		SerialNumber:          randomSerial(),
		Subject:               pkix.Name{CommonName: "Kodkod"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            1,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)

	ca, err := x509.ParseCertificate(raw)
	if err != nil {
		return err
	}
	s.caCert, s.caKey = ca, key
	WriteCA(filepath.Join(caDir, "kodkod.crt"), filepath.Join(caDir, "kodkod.key"), ca, key)
	return nil
}

// GetOrCreateServerCert 颁发域名证书
func (s *Service) GetOrCreateServerCert(domain string) (tls.Certificate, error) {
	if cached, ok := s.serverPool.Load(domain); ok {
		return cached.(tls.Certificate), nil
	}
	s.mu.Lock()
	caCert, caKey := s.caCert, s.caKey
	s.mu.Unlock()
	if caCert == nil {
		return tls.Certificate{}, os.ErrNotExist
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return tls.Certificate{}, err
	}
	notBefore := time.Now().AddDate(0, 0, -1)
	notAfter := time.Now().AddDate(1, 0, 0)
	if caCert.NotBefore.After(notBefore) {
		notBefore = caCert.NotBefore
	}
	if caCert.NotAfter.Before(notAfter) {
		notAfter = caCert.NotAfter
	}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	template := &x509.Certificate{
		SerialNumber:          randomSerial(),
		Subject:               pkix.Name{CommonName: domain},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           ips,
		DNSNames:              []string{domain},
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, caCert, &key.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	pair, err := tls.X509KeyPair(
		pemEncode("CERTIFICATE", raw),
		pemEncode("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key)),
	)
	if err != nil {
		return tls.Certificate{}, err
	}
	s.serverPool.Store(domain, pair)
	return pair, nil
}

// RawCA 导出CA原始证书字节
func (s *Service) RawCA() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.caCert == nil {
		return nil
	}
	return s.caCert.Raw
}

// pemEncode PEM编码
func pemEncode(blockType string, data []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: data})
}

// randomSerial 序列号
func randomSerial() *big.Int {
	data := make([]byte, 16)
	rand.Read(data)
	return new(big.Int).SetBytes(data)
}

// AppDataCertDir 证书目录(LOCALAPPDATA, 父子进程共用)
func AppDataCertDir() string {
	if appData := os.Getenv("LOCALAPPDATA"); appData != "" {
		return filepath.Join(appData, "Kodkod", "cert")
	}
	return filepath.Join("cert")
}

// RemoveCAFiles 清理磁盘上的CA文件(LOCALAPPDATA),尽力而为
func RemoveCAFiles() {
	caDir := AppDataCertDir()
	os.Remove(filepath.Join(caDir, "kodkod.crt"))
	os.Remove(filepath.Join(caDir, "kodkod.key"))
}

// LoadCA 从磁盘加载CA
func LoadCA(caCertPath string, caKeyPath string) (*x509.Certificate, *rsa.PrivateKey, error) {
	pemCert, err := os.ReadFile(caCertPath)
	if err != nil {
		return nil, nil, err
	}
	pemKey, err := os.ReadFile(caKeyPath)
	if err != nil {
		return nil, nil, err
	}
	block, _ := pem.Decode(pemCert)
	keyBlock, _ := pem.Decode(pemKey)
	if block == nil || keyBlock == nil {
		return nil, nil, os.ErrNotExist
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return ca, key, nil
}

// WriteCA 写入CA文件
func WriteCA(caCertPath string, caKeyPath string, ca *x509.Certificate, key *rsa.PrivateKey) error {
	os.MkdirAll(filepath.Dir(caCertPath), 0755)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})
	if err := os.WriteFile(caCertPath, certPEM, 0644); err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return os.WriteFile(caKeyPath, keyPEM, 0600)
}

// LoadFrom 从目录加载已有CA
func (s *Service) LoadFrom(caDir string) error {
	ca, key, err := LoadCA(
		filepath.Join(caDir, "kodkod.crt"),
		filepath.Join(caDir, "kodkod.key"),
	)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.caCert, s.caKey = ca, key
	s.mu.Unlock()
	return nil
}
