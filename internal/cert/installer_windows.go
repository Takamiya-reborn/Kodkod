package cert

import (
	"crypto/sha1"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// crypt32 证书库API
var crypt32 = syscall.NewLazyDLL("crypt32.dll")

var (
	procOpenStore     = crypt32.NewProc("CertOpenStore")
	procAddEnc        = crypt32.NewProc("CertAddEncodedCertificateToStore")
	procEnumCerts     = crypt32.NewProc("CertEnumCertificatesInStore")
	procGetProp       = crypt32.NewProc("CertGetCertificateContextProperty")
	procDeleteCert    = crypt32.NewProc("CertDeleteCertificateFromStore")
	procCloseStore    = crypt32.NewProc("CertCloseStore")
	procCreateCtx     = crypt32.NewProc("CertCreateCertificateContext")
	procFreeCtx       = crypt32.NewProc("CertFreeCertificateContext")
	procSerializeElem = crypt32.NewProc("CertSerializeCertificateStoreElement")
)

const (
	provSystem        = 10         // CERT_STORE_PROV_SYSTEM
	encType           = 65537      // X509_ASN_ENCODING|PKCS_7_ASN_ENCODING
	storeCurrentUser  = 0x00010000 // CERT_SYSTEM_STORE_CURRENT_USER
	storeLocalMachine = 0x00020000 // CERT_SYSTEM_STORE_LOCAL_MACHINE
	storeReadOnly     = 0x00008000 // CERT_STORE_READONLY_FLAG(免提权读取)
	addAlways         = 4          // CERT_STORE_ADD_ALWAYS
	sha1Prop          = 3          // CERT_SHA1_HASH_PROP_ID
)

type certContext struct {
	EncodingType uint32
	Buffer       *byte
	Length       uint32
	Info         *byte
	ProvHandle   uintptr
}

// storeName 存储名(诊断用)
func storeName(flags uint32) string {
	if flags&storeLocalMachine != 0 {
		return "LocalMachine"
	}
	if flags&storeCurrentUser != 0 {
		return "CurrentUser"
	}
	return "未知存储"
}

// openRootStore 打开Root存储, 店名须UTF-16(窄字节开成幽灵存储)
func openRootStore(flags uint32) uintptr {
	name, _ := syscall.UTF16PtrFromString("Root")
	handle, _, _ := procOpenStore.Call(
		provSystem,
		encType,
		0,
		uintptr(flags),
		uintptr(unsafe.Pointer(name)),
	)
	return handle
}

// asCertContext 还原CERT_CONTEXT指针(GC不管理, vet误报)
func asCertContext(raw uintptr) *certContext {
	return (*certContext)(unsafe.Pointer(raw))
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

// InstallCA CA装入信任根, LM失败回落CU
func (s *Service) InstallCA() error {
	caBytes := s.RawCA()
	if caBytes == nil {
		return errors.New("CA未加载")
	}
	errLM := addToStore(storeLocalMachine, caBytes)
	if errLM == nil {
		return nil
	}
	errCU := addToStore(storeCurrentUser, caBytes)
	if errCU == nil {
		return nil
	}
	return fmt.Errorf("LocalMachine: %v; CurrentUser: %v", errLM, errCU)
}

// addToStore 装入Root存储: CU注册表静默, LM走crypt32(需提权)
func addToStore(flags uint32, caBytes []byte) error {
	caHash := fingerprint(caBytes)
	if flags&storeCurrentUser != 0 {
		return addToCurrentUserRoot(caBytes, caHash)
	}
	store := openRootStore(flags)
	if store == 0 {
		return fmt.Errorf("%s CertOpenStore失败", storeName(flags))
	}
	defer procCloseStore.Call(store, 0)

	// 清同名旧CA, prev=0重启枚举会死循环
	foreign := collectForeignHashes(store, caHash)
	if err := deleteHashes(flags, foreign); err != nil {
		return err
	}

	result, _, callErr := procAddEnc.Call(store, encType,
		uintptr(unsafe.Pointer(&caBytes[0])),
		uintptr(len(caBytes)),
		addAlways,
		0,
	)
	if result == 0 {
		return fmt.Errorf("%s 添加失败: %v", storeName(flags), callErr)
	}
	return nil
}

// addToCurrentUserRoot 注册表静默装入HKCU Root
func addToCurrentUserRoot(caBytes []byte, caHash [20]byte) error {
	if store := openRootStore(storeCurrentUser); store != 0 {
		foreign := collectForeignHashes(store, caHash)
		procCloseStore.Call(store, 0)
		if err := deleteHashes(storeCurrentUser, foreign); err != nil {
			return err
		}
	}
	if !registryAddCurrentUserRoot(caBytes) {
		return fmt.Errorf("CurrentUser 注册表静默安装失败")
	}
	return nil
}

// registryAddCurrentUserRoot 写HKCU Root注册表键, 静默信任CA
func registryAddCurrentUserRoot(der []byte) bool {
	blob, ok := serializeCertElement(der)
	if !ok {
		return false
	}
	hash := sha1.Sum(der)
	name := strings.ToUpper(hex.EncodeToString(hash[:]))
	key, _, err := registry.CreateKey(registry.CURRENT_USER, currentUserRootPath+`\`+name+`\Blob`, registry.SET_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	return key.SetBinaryValue("Blob", blob) == nil
}

// serializeCertElement 生成注册表Blob序列化元素
func serializeCertElement(der []byte) ([]byte, bool) {
	ctxRaw, _, _ := procCreateCtx.Call(
		encType,
		uintptr(unsafe.Pointer(&der[0])),
		uintptr(len(der)),
	)
	if ctxRaw == 0 {
		return nil, false
	}
	defer procFreeCtx.Call(ctxRaw)
	var size uint32
	procSerializeElem.Call(ctxRaw, 0, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return nil, false
	}
	buf := make([]byte, size)
	if ok, _, _ := procSerializeElem.Call(
		ctxRaw, 0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	); ok == 0 {
		return nil, false
	}
	return buf, true
}

// currentUserRootPath HKCU Root注册表视图, 键名为SHA1指纹
const currentUserRootPath = `Software\Microsoft\SystemCertificates\Root\Certificates`

// registryDeleteCert 按指纹删HKCU Root键, 静默, 键不存在视为成功
func registryDeleteCert(hash [20]byte) bool {
	name := strings.ToUpper(hex.EncodeToString(hash[:]))
	// 先清Blob子键再删本体
	certPath := currentUserRootPath + `\` + name
	key, err := registry.OpenKey(registry.CURRENT_USER, certPath, registry.READ|windows.DELETE)
	if err != nil {
		return errors.Is(err, syscall.ERROR_FILE_NOT_FOUND)
	}
	subs, _ := key.ReadSubKeyNames(-1)
	for _, sub := range subs {
		registry.DeleteKey(key, sub)
	}
	key.Close()
	root, err := registry.OpenKey(registry.CURRENT_USER, currentUserRootPath, windows.DELETE)
	if err != nil {
		return false
	}
	defer root.Close()
	err = registry.DeleteKey(root, name)
	if err == nil {
		return true
	}
	return errors.Is(err, syscall.ERROR_FILE_NOT_FOUND)
}

// collectForeignHashes 枚举收集同名旧CA指纹(只读)
func collectForeignHashes(store uintptr, caHash [20]byte) [][20]byte {
	var hashes [][20]byte
	var prev uintptr
	for {
		ctxRaw, _, _ := procEnumCerts.Call(store, prev)
		if ctxRaw == 0 {
			break
		}
		ctx := asCertContext(ctxRaw)
		hash := getHash(ctx)
		if hash != caHash &&
			(sameSubject(ctx, "kodkod.crt") || sameSubject(ctx, "Kodkod") || sameSubject(ctx, "ca")) {
			hashes = append(hashes, hash)
		}
		prev = ctxRaw
	}
	return hashes
}

// deleteHashes 删除指定指纹: CU注册表静默, LM走API
func deleteHashes(flags uint32, hashes [][20]byte) error {
	if len(hashes) == 0 {
		return nil
	}
	if flags&storeCurrentUser != 0 {
		var failed []string
		for _, hash := range hashes {
			if !registryDeleteCert(hash) {
				failed = append(failed, strings.ToUpper(hex.EncodeToString(hash[:])))
			}
		}
		if len(failed) > 0 {
			return fmt.Errorf("%s 注册表删除旧CA失败: %v", storeName(flags), failed)
		}
		return nil
	}
	store := openRootStore(flags)
	if store == 0 {
		return fmt.Errorf("%s CertOpenStore失败", storeName(flags))
	}
	defer procCloseStore.Call(store, 0)
	targets := make(map[[20]byte]bool, len(hashes))
	for _, hash := range hashes {
		targets[hash] = true
	}
	var prev uintptr
	for {
		ctxRaw, _, _ := procEnumCerts.Call(store, prev)
		if ctxRaw == 0 {
			break
		}
		ctx := asCertContext(ctxRaw)
		if targets[getHash(ctx)] {
			if deleted, _, err := procDeleteCert.Call(ctxRaw); deleted == 0 {
				return fmt.Errorf("%s 删除同名旧CA失败: %v", storeName(flags), err)
			}
			prev = 0
			continue
		}
		prev = ctxRaw
	}
	return nil
}

// storeContains 检查指定存储是否已包含目标证书
func storeContains(flags uint32, caHash [20]byte) bool {
	store := openRootStore(flags)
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
		ctx := asCertContext(ctxRaw)
		if getHash(ctx) == caHash {
			return true
		}
		prev = ctxRaw
	}
	return false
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

// RemoveCA 双存储删CA, 尽力而为
func RemoveCA(commonName string) {
	removeFromStore(storeLocalMachine, commonName)
	removeFromStore(storeCurrentUser, commonName)
}

// removeFromStore 只读枚举收集指纹再删, 避免边删边枚举死循环
func removeFromStore(flags uint32, commonName string) {
	var hashes [][20]byte
	if store := openRootStore(flags); store != 0 {
		var prev uintptr
		for {
			ctxRaw, _, _ := procEnumCerts.Call(store, prev)
			if ctxRaw == 0 {
				break
			}
			ctx := asCertContext(ctxRaw)
			if sameSubject(ctx, commonName) {
				hashes = append(hashes, getHash(ctx))
			}
			prev = ctxRaw
		}
		procCloseStore.Call(store, 0)
	}
	deleteHashes(flags, hashes)
}

// storeContainsForeign 查同名旧CA残留(致0x80096004)
func storeContainsForeign(flags uint32, caHash [20]byte) bool {
	store := openRootStore(flags)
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
		ctx := asCertContext(ctxRaw)
		if sameSubject(ctx, "Kodkod") && getHash(ctx) != caHash {
			return true
		}
		prev = ctxRaw
	}
	return false
}

// IsInstalled 当前CA已装且LM无同名旧CA残留
func (s *Service) IsInstalled() bool {
	caBytes := s.RawCA()
	if caBytes == nil {
		return false
	}
	caHash := fingerprint(caBytes)
	if !storeContains(storeCurrentUser, caHash) &&
		!storeContains(storeLocalMachine|storeReadOnly, caHash) {
		return false
	}
	return !storeContainsForeign(storeLocalMachine|storeReadOnly, caHash)
}
