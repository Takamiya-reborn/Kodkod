package cert

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"
	"unsafe"
)

func TestGetHashReturnsCertificateFingerprint(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Kodkod test"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	procCreateContext := crypt32.NewProc("CertCreateCertificateContext")
	ctxRaw, _, callErr := procCreateContext.Call(
		65537,
		uintptr(unsafe.Pointer(&der[0])),
		uintptr(len(der)),
	)
	if ctxRaw == 0 {
		t.Fatalf("CertCreateCertificateContext failed: %v", callErr)
	}
	defer crypt32.NewProc("CertFreeCertificateContext").Call(ctxRaw)

	got := getHash((*certContext)(unsafe.Pointer(ctxRaw)))
	want := fingerprint(der)
	if got != want {
		t.Fatalf("certificate hash = %x, want %x", got, want)
	}
}
