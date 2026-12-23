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

// certContext CERT_CONTEXT
type certContext struct {
	EncodingType uint32
	Buffer       *byte
	Length       uint32
	Info         *byte
	ProvHandle   uintptr
}

// storeName 存储显示名(诊断用)
func storeName(flags uint32) string {
	if flags&storeLocalMachine != 0 {
		return "LocalMachine"
	}
	if flags&storeCurrentUser != 0 {
		return "CurrentUser"
	}
	return "未知存储"
}

// openRootStore 打开Root存储(0=当前用户, storeLocalMachine=本机)
// 注意: CERT_STORE_PROV_SYSTEM(10)为SYSTEM_W变体,店名必须传UTF-16,
// 传窄字节会被解析成乱码店名,静默打开一个幽灵存储(注册表可见潒瑯残留)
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

// asCertContext 还原Win32返回的CERT_CONTEXT指针。
// 指针由crypt32分配并持有,按Win32约定在传回API或关闭存储前有效,
// Go GC不参与其生命周期;vet的unsafeptr无法证明该契约,属预期误报。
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

// InstallCA CA装入信任根
// LocalMachine需提权,失败回落CurrentUser(免提权)
// 失败时返回包含各存储原因的错误,便于日志诊断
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

// addToStore 装入指定Root存储(替换同名旧证书)
// CurrentUser: 注册表直写静默安装(CertAdd/DeleteCertificateFromStore对Root必弹系统确认框)
// LocalMachine: crypt32 API,仅提权子进程可达(权限即门槛,无系统弹窗)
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

	// 清理同名旧CA
	// 枚举只读收集指纹,LocalMachine删除失败(未提权)报错走UAC兜底,
	// 不可prev=0重启枚举: 证书未被移除会再次命中同一证书,构成死循环。
	foreign := collectForeignHashes(store, caHash)
	if err := deleteHashes(flags, foreign); err != nil {
		return err
	}

	// 添加新证书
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

// addToCurrentUserRoot 清理同名旧CA后经注册表静默装入HKCU Root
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

// registryAddCurrentUserRoot 写入HKCU Root注册表视图,静默信任CA
// 写入内容为CertSerializeCertificateStoreElement生成的序列化证书元素,
// 与crypt32自身写盘格式一致,枚举/schannel链验证均实时可见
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

// serializeCertElement 生成crypt32序列化证书元素(注册表Blob值的格式)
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

// currentUserRootPath HKCU Root存储的注册表视图
// CurrentUser\Root即此路径,注册表键名为证书SHA1指纹大写hex
const currentUserRootPath = `Software\Microsoft\SystemCertificates\Root\Certificates`

// registryDeleteCert 按指纹从HKCU Root注册表视图删除证书键
// CertDeleteCertificateFromStore对Root存储必弹系统确认框且无开关,
// 直接删注册表键是标准静默删除方式,效果与API一致(schannel实时读取该视图)
// 键不存在视为成功: 枚举视图合并了LocalMachine等物理存储,
// 非HKCU的证书删除不了也无需删除,由UAC提权路径负责清理
func registryDeleteCert(hash [20]byte) bool {
	name := strings.ToUpper(hex.EncodeToString(hash[:]))
	// 证书键下挂Blob子键,RegDeleteKey不递归,先清子键再删本体
	certPath := currentUserRootPath + `\` + name
	key, err := registry.OpenKey(registry.CURRENT_USER, certPath, registry.READ|windows.DELETE)
	if err != nil {
		// 键不存在 → 证书不在CurrentUser物理存储,目标已达成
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
	// 本体也不存在 → 同样视为达成
	return errors.Is(err, syscall.ERROR_FILE_NOT_FOUND)
}

// collectForeignHashes 枚举存储收集同名旧CA指纹(只读,不触发任何系统交互)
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

// deleteHashes 删除指定指纹的证书
// CurrentUser: 注册表静默删除(Root存储API删除必弹系统确认框)
// LocalMachine: API删除,仅提权子进程可成功(不弹确认框,权限即门槛)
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

// RemoveCA 从信任根删除CA(卸载清理,双存储尽力而为)
func RemoveCA(commonName string) {
	removeFromStore(storeLocalMachine, commonName)
	removeFromStore(storeCurrentUser, commonName)
}

// removeFromStore 从指定Root存储删除指定CN证书(卸载清理,尽力而为)
// 枚举只读收集指纹再删除,避免边删边枚举的prev=0重启死循环;
// CurrentUser删除经注册表静默完成,无系统确认框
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

// storeContainsForeign 检查指定视图中是否存在CN=Kodkod但指纹不同的旧CA
// 同名新旧CA并存会导致schannel配错根(签名验证失败0x80096004)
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

// IsInstalled 检查当前CA是否已正确安装
// 条件: 当前CA在任一存储可见,且LocalMachine中无同名旧CA残留
// 检测为只读打开,非提权也可进行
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
