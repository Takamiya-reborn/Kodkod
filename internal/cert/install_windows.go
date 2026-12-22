package cert

import (
	"crypto/sha1"
	"crypto/x509"
	"os"
	"syscall"
	"unsafe"
)

var (
	crypt32           = syscall.NewLazyDLL("crypt32.dll")
	procCertOpenStore = crypt32.NewProc("CertOpenStore")
	procCertAdd       = crypt32.NewProc("CertAddEncodedCertificateToStore")
	procCertEnum      = crypt32.NewProc("CertEnumCertificatesInStore")
	procCertDelete    = crypt32.NewProc("CertDeleteCertificateFromStore")
	procCertFree      = crypt32.NewProc("CertFreeCertificateContext")
	procCertGetProp   = crypt32.NewProc("CertGetCertificateContextProperty")
)

const (
	provSystem        = 10
	storeLocalMachine = 0x00020000
	propSHA1Hash      = 3
)

// CERT_CONTEXT Win32 CERT_CONTEXT 结构
type CERT_CONTEXT struct {
	EncodingType uint32
	Buffer       *byte
	Length       uint32
	Info         *byte
	Size         uint32
}

// openRootStore 打开 LocalMachine\Root 证书存储
func openRootStore() uintptr {
	name, _ := syscall.UTF16PtrFromString("Root")
	handle, _, _ := procCertOpenStore.Call(
		uintptr(provSystem),
		0x10001,
		0,
		uintptr(storeLocalMachine),
		uintptr(unsafe.Pointer(name)),
	)
	return handle
}

// getCertHash 获取证书的 SHA1 指纹
func getCertHash(ctx *CERT_CONTEXT) string {
	buf := make([]byte, 20)
	needed := uint32(len(buf))
	ok, _, _ := procCertGetProp.Call(
		uintptr(unsafe.Pointer(ctx)),
		uintptr(propSHA1Hash),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(needed),
		uintptr(unsafe.Pointer(&needed)),
	)
	if ok == 0 {
		return ""
	}
	return string(buf)
}

// InstallCA 安装并信任CA证书
// LocalMachine\Root 中删除同名旧证书，再添加新证书
func InstallCA(dir string, commonName string) error {
	caCertPath := CertFilePath(dir)
	certBytes, err := os.ReadFile(caCertPath)
	if err != nil {
		return err
	}
	ourHash := hashCertBytes(certBytes)
	store := openRootStore()
	if store == 0 {
		return syscall.Errno(0x8007000B)
	}
	defer procCertCloseStore.Call(store, 0)

	// 枚举并删除同名旧证书
	var prev uintptr
	for {
		ctx, _, _ := procCertEnum.Call(store, prev)
		if ctx == 0 {
			break
		}
		if isSameSubject((*CERT_CONTEXT)(unsafe.Pointer(ctx)), commonName) && getCertHash((*CERT_CONTEXT)(unsafe.Pointer(ctx))) != ourHash {
			// 删除之后 Enum 自动释放 ctx
			procCertDelete.Call(ctx)
			prev = 0
			continue
		}
		prev = ctx
	}

	// 如果指纹已经存在，无需重复添加
	prev = 0
	for {
		ctx, _, _ := procCertEnum.Call(store, prev)
		if ctx == 0 {
			break
		}
		if getCertHash((*CERT_CONTEXT)(unsafe.Pointer(ctx))) == ourHash {
			return nil
		}
		prev = ctx
	}

	// 添加新证书
	ok, _, _ := procCertAdd.Call(
		store,
		0x10001,
		uintptr(unsafe.Pointer(&certBytes[0])),
		uintptr(len(certBytes)),
		6,
		0,
	)
	if ok == 0 {
		return syscall.Errno(0x80004005)
	}
	return nil
}

// hashCertBytes 计算证书字节指纹
func hashCertBytes(certBytes []byte) string {
	// 优先解析相同哈希：Windows 指纹 = SHA1(全字节)
	digest := sha1.Sum(certBytes)
	return string(digest[:])
}

// procCertCloseStore 关闭证书存储
var procCertCloseStore = crypt32.NewProc("CertCloseStore")

// isSameSubject 检查证书 CommonName 是否匹配
func isSameSubject(ctx *CERT_CONTEXT, commonName string) bool {
	// 从原始字节直接解析主语CN
	start := uintptr(unsafe.Pointer(ctx.Buffer))
	length := int(ctx.Length)
	buffer := unsafe.Slice((*byte)(unsafe.Pointer(start)), length)
	return containsSubjectName(buffer, commonName)
}

// containsSubjectName 从证书原始字节粗略检查 CN 是否出现
// 直接用解析函数会引入依赖，这里用紧凑匹配足够可靠
func containsSubjectName(certBytes []byte, commonName string) bool {
	parsed, err := x509.ParseCertificate(certBytes)
	if err != nil {
		return false
	}
	return parsed.Subject.CommonName == commonName
}
