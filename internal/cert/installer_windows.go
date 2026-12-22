package cert

import (
	"crypto/sha1"
	"crypto/x509"
	"syscall"
	"unsafe"
)

// crypt32 证书库API
var crypt32 = syscall.NewLazyDLL("crypt32.dll")

var (
	procOpenStore  = crypt32.NewProc("CertOpenStore")
	procAddEnc     = crypt32.NewProc("CertAddEncodedCertificateToStore")
	procEnumCerts  = crypt32.NewProc("CertEnumCertificatesInStore")
	procGetProp    = crypt32.NewProc("CertGetCertificateContextProperty")
	procDeleteCert = crypt32.NewProc("CertDeleteCertificateFromStore")
	procCloseStore = crypt32.NewProc("CertCloseStore")
)

const (
	provSystem        = 10         // CERT_STORE_PROV_SYSTEM
	storeLocalMachine = 0x00020000 // CERT_SYSTEM_STORE_LOCAL_MACHINE
	sha1Prop          = 3          // CERT_SHA1_HASH_PROP_ID
)

// certContext CERT_CONTEXT
type certContext struct {
	EncodingType uint32
	Buffer       *byte
	Length       uint32
	Info         *byte
	ProvHandle   uintptr
}

// openRootStore 打开 LocalMachine\Root
func openRootStore() uintptr {
	name, _ := syscall.BytePtrFromString("Root")
	handle, _, _ := procOpenStore.Call(
		10,
		65537,
		0,
		storeLocalMachine,
		uintptr(unsafe.Pointer(name)),
	)
	return handle
}

// getHash 证书SHA1指纹
func getHash(ctx *certContext) [20]byte {
	var hash [20]byte
	needed := uint32(len(hash))
	procGetProp.Call(
		uintptr(unsafe.Pointer(ctx)),
		sha1Prop,
		uintptr(unsafe.Pointer(&hash[0])),
		uintptr(unsafe.Pointer(&needed)),
	)
	return hash
}

// InstallCA CA装入信任根
// 返回是否成功(非提权时LocalMachine写入失败)
func (s *Service) InstallCA() bool {
	caBytes := s.RawCA()
	if caBytes == nil {
		return false
	}
	caHash := fingerprint(caBytes)
	store := openRootStore()
	if store == 0 {
		return false
	}
	defer procCloseStore.Call(store, 0)

	// 删除同名旧证书
	var prev uintptr
	for {
		ctxRaw, _, _ := procEnumCerts.Call(store, prev)
		if ctxRaw == 0 {
			break
		}
		ctx := (*certContext)(unsafe.Pointer(ctxRaw))
		if getHash(ctx) == caHash {
			prev = ctxRaw
			continue
		}
		if sameSubject(ctx, "kodkod.crt") || sameSubject(ctx, "Kodkod") || sameSubject(ctx, "ca") {
			procDeleteCert.Call(ctxRaw)
			prev = 0
			continue
		}
		prev = ctxRaw
	}

	// 添加新证书
	result, _, _ := procAddEnc.Call(store, 65537,
		uintptr(unsafe.Pointer(&caBytes[0])),
		uintptr(len(caBytes)),
		4,
		0,
	)
	return result != 0
}

// sameSubject 检查证书CN
func sameSubject(ctx *certContext, commonName string) bool {
	if ctx.Buffer == nil {
		return false
	}
	bytes := unsafe.Slice(ctx.Buffer, ctx.Length)
	parsed, err := x509.ParseCertificate(bytes)
	if err != nil {
		return false
	}
	return parsed.Subject.CommonName == commonName
}

// fingerprint 证书指纹
func fingerprint(data []byte) [20]byte {
	return sha1.Sum(data)
}

// RemoveCA 从信任根删除CA(卸载清理)
func RemoveCA(commonName string) {
	store := openRootStore()
	if store == 0 {
		return
	}
	defer procCloseStore.Call(store, 0)
	var prev uintptr
	for {
		ctxRaw, _, _ := procEnumCerts.Call(store, prev)
		if ctxRaw == 0 {
			break
		}
		ctx := (*certContext)(unsafe.Pointer(ctxRaw))
		if sameSubject(ctx, commonName) {
			procDeleteCert.Call(ctxRaw)
			prev = 0
			continue
		}
		prev = ctxRaw
	}
}

// IsInstalled 检查当前CA是否已安装到信任根。
func (s *Service) IsInstalled() bool {
	caBytes := s.RawCA()
	if caBytes == nil {
		return false
	}
	caHash := fingerprint(caBytes)
	store := openRootStore()
	if store == 0 {
		return false
	}
	defer procCloseStore.Call(store, 0)
	var prev uintptr
	for {
		ctxRaw, _, _ := procEnumCerts.Call(store, prev)
		if ctxRaw == 0 {
			break
		}
		ctx := (*certContext)(unsafe.Pointer(ctxRaw))
		if getHash(ctx) == caHash {
			return true
		}
		prev = ctxRaw
	}
	return false
}
