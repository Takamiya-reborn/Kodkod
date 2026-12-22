package cert

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Service 证书服务：本地CA + 按域名颁发证书
type Service struct {
	mu         sync.Mutex
	caCert     *x509.Certificate
	caKey      *rsa.PrivateKey
	caTLS      tls.Certificate
	serverPool sync.Map
}

// X509KeyPairGenerator 生成包含CA签名的证书
func (s *Service) createCACertIfNotExists(caCertPath string, caKeyPath string) error {
	if cert, key, err := LoadCA(caCertPath, caKeyPath); err == nil {
		s.caCert, s.caKey = cert, key
		s.caTLS = tls.Certificate{Certificate: [][]byte{cert.Raw}}
		return nil
	}
	notBefore := time.Now().AddDate(0, 0, -1)
	notAfter := time.Now().AddDate(10, 0, 0)
	ca, key, err := createCACertificate("Kodkod", notBefore, notAfter)
	if err != nil {
		return err
	}
	os.Remove(caCertPath)
	os.Remove(caKeyPath)
	if err := WriteCA(caCertPath, caKeyPath, ca, key); err != nil {
		return err
	}
	s.caCert, s.caKey = ca, key
	s.caTLS = tls.Certificate{Certificate: [][]byte{ca.Raw}}
	return nil
}

// LoadCA 从磁盘加载CA证书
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
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

// WriteCA 写入CA证书（PEM格式）
func WriteCA(caCertPath string, caKeyPath string, ca *x509.Certificate, key *rsa.PrivateKey) error {
	os.MkdirAll(filepath.Dir(caCertPath), 0755)
	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: ca.Raw,
	})
	if err := os.WriteFile(caCertPath, certPEM, 0644); err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	return os.WriteFile(caKeyPath, keyPEM, 0600)
}

// createCACertificate 创建CA证书
func createCACertificate(subjectName string, notBefore time.Time, notAfter time.Time) (*x509.Certificate, *rsa.PrivateKey, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          randomSerial(),
		Subject:               pkix.Name{CommonName: subjectName},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLen:            1,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCRLSign | x509.KeyUsageCertSign,
	}
	certBytes, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(certBytes)
	if err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

// randomSerial 随机序列号
func randomSerial() *big.Int {
	serialBytes := make([]byte, 16)
	rand.Read(serialBytes)
	return new(big.Int).SetBytes(serialBytes)
}

// GetOrCreateServerCert 获取或生成指定域名证书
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
	certPEM, keyPEM, err := s.createEndCertificate(caCert, caKey, domain)
	if err != nil {
		return tls.Certificate{}, err
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, err
	}
	s.serverPool.Store(domain, pair)
	return pair, nil
}

// createEndCertificate 用CA给域名颁发证书
func (s *Service) createEndCertificate(caCert *x509.Certificate, caKey *rsa.PrivateKey, domain string) ([]byte, []byte, error) {
	notBefore := time.Now().AddDate(0, 0, -1)
	notAfter := time.Now().AddDate(1, 0, 0)
	if caCert.NotBefore.After(notBefore) {
		notBefore = caCert.NotBefore
	}
	if caCert.NotAfter.Before(notAfter) {
		notAfter = caCert.NotAfter
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, err
	}
	dnsNames := []string{domain}
	if hostname, hnErr := os.Hostname(); hnErr == nil {
		dnsNames = append(dnsNames, hostname)
	}
	ips := []net.IP{net.IPv4(127, 0, 0, 1)}
	if parsed := net.ParseIP("::1"); parsed != nil {
		ips = append(ips, parsed)
	}
	template := &x509.Certificate{
		SerialNumber:          randomSerial(),
		Subject:               pkix.Name{CommonName: domain},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           ips,
		DNSNames:              dnsNames,
	}
	certBytes, err := x509.CreateCertificate(rand.Reader, template, caCert, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return certPEM, keyPEM, nil
}

// Start 获取或者生成CA证书
func (s *Service) Start(dir string) error {
	caCertPath := filepath.Join(dir, "ca.crt")
	caKeyPath := filepath.Join(dir, "ca.key")
	return s.createCACertIfNotExists(caCertPath, caKeyPath)
}

// CertFilePath CA证书路径
func CertFilePath(dir string) string { return filepath.Join(dir, "ca.crt") }
