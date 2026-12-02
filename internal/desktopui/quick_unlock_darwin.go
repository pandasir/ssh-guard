package desktopui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"golang.org/x/sys/unix"
)

const touchIDService = "com.pandasir.sshguard.quick-unlock.v1"

type touchID struct {
	boot              string
	clock             func(int32) uint64
	group             objc.ID // retained, immutable entitlement value
	keys              map[string]objc.ID
	release           func(objc.ID)
	dataLength        func(objc.ID) int
	dataBytes         func(objc.ID) *byte
	mutableData       func(objc.ID, int) objc.ID
	setDataLength     func(objc.ID, int)
	mutableBytes      func(objc.ID) *byte
	accessControl     func(objc.ID, objc.ID, uintptr, *objc.ID) objc.ID
	add, copyMatching func(objc.ID, *objc.ID) int32
	delete            func(objc.ID) int32
}

var loadTouchID = sync.OnceValue(func() *touchID {
	load := func(name string) uintptr {
		h, _ := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		return h
	}
	core, foundation, la, security := load("CoreFoundation"), load("Foundation"), load("LocalAuthentication"), load("Security")
	libc, _ := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW)
	boot, err := unix.Sysctl("kern.bootsessionuuid")
	if err != nil || boot == "" || core == 0 || foundation == 0 || la == 0 || security == 0 || libc == 0 {
		return nil
	}
	t := &touchID{boot: boot, keys: make(map[string]objc.ID)}
	var symbol func(uintptr, string) *objc.ID
	purego.RegisterLibFunc(&symbol, libc, "dlsym")
	for _, name := range []string{"kSecClass", "kSecClassGenericPassword", "kSecAttrService", "kSecAttrAccount", "kSecAttrAccessGroup",
		"kSecUseDataProtectionKeychain", "kSecUseAuthenticationContext", "kSecAttrAccessControl", "kSecAttrAccessibleWhenUnlockedThisDeviceOnly",
		"kSecValueData", "kSecReturnData"} {
		if p := symbol(security, name); p != nil {
			t.keys[name] = *p
		} else {
			return nil
		}
	}
	p := symbol(core, "kCFBooleanTrue")
	if p == nil {
		return nil
	}
	t.keys["true"] = *p
	purego.RegisterLibFunc(&t.clock, libc, "clock_gettime_nsec_np")
	purego.RegisterLibFunc(&t.release, core, "CFRelease")
	purego.RegisterLibFunc(&t.dataLength, core, "CFDataGetLength")
	purego.RegisterLibFunc(&t.dataBytes, core, "CFDataGetBytePtr")
	purego.RegisterLibFunc(&t.mutableData, core, "CFDataCreateMutable")
	purego.RegisterLibFunc(&t.setDataLength, core, "CFDataSetLength")
	purego.RegisterLibFunc(&t.mutableBytes, core, "CFDataGetMutableBytePtr")
	purego.RegisterLibFunc(&t.accessControl, security, "SecAccessControlCreateWithFlags")
	purego.RegisterLibFunc(&t.add, security, "SecItemAdd")
	purego.RegisterLibFunc(&t.copyMatching, security, "SecItemCopyMatching")
	purego.RegisterLibFunc(&t.delete, security, "SecItemDelete")
	var createTask func(objc.ID) objc.ID
	var entitlement func(objc.ID, objc.ID, *objc.ID) objc.ID
	purego.RegisterLibFunc(&createTask, security, "SecTaskCreateFromSelf")
	purego.RegisterLibFunc(&entitlement, security, "SecTaskCopyValueForEntitlement")
	defer objcPool()()
	task := createTask(0)
	if task == 0 {
		return nil
	}
	defer t.release(task)
	group := entitlement(task, nsString("com.apple.application-identifier"), nil)
	if group == 0 {
		return nil
	}
	groups := entitlement(task, nsString("keychain-access-groups"), nil)
	if groups == 0 {
		t.release(group)
		return nil
	}
	defer t.release(groups)
	if !objc.Send[bool](groups, objc.RegisterName("containsObject:"), group) {
		t.release(group)
		return nil
	}
	t.group = group
	return t
})

func newQuickUnlockPlatform() quickUnlockPlatform {
	if platform := loadTouchID(); platform != nil {
		return platform
	}
	return nil
}

func objcPool() func() {
	runtime.LockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	return func() {
		pool.Send(objc.RegisterName("drain"))
		runtime.UnlockOSThread()
	}
}

func nsString(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), s)
}

func (t *touchID) clockNow() (string, time.Duration, error) {
	// CLOCK_MONOTONIC_RAW advances while the system is asleep.
	now := time.Duration(t.clock(unix.CLOCK_MONOTONIC_RAW))
	if now <= 0 {
		return "", 0, errQuickUnavailable
	}
	return t.boot, now, nil
}

func (t *touchID) biometry() (string, error) {
	defer objcPool()()
	la := objc.ID(objc.GetClass("LAContext")).Send(objc.RegisterName("new"))
	defer la.Send(objc.RegisterName("release"))
	const biometricsPolicy, touchIDType = 1, 1
	if !objc.Send[bool](la, objc.RegisterName("canEvaluatePolicy:error:"), biometricsPolicy, uintptr(0)) ||
		objc.Send[int](la, objc.RegisterName("biometryType")) != touchIDType {
		return "", errQuickUnavailable
	}
	domainState := objc.RegisterName("domainState")
	var data objc.ID
	if objc.Send[bool](la, objc.RegisterName("respondsToSelector:"), domainState) {
		data = la.Send(domainState).Send(objc.RegisterName("biometry")).Send(objc.RegisterName("stateHash"))
	} else {
		data = la.Send(objc.RegisterName("evaluatedPolicyDomainState"))
	}
	if data == 0 {
		return "", errQuickUnavailable
	}
	length := t.dataLength(data)
	if length <= 0 || length > 4096 {
		return "", errQuickUnavailable
	}
	digest := sha256.Sum256(unsafe.Slice(t.dataBytes(data), length))
	return hex.EncodeToString(digest[:]), nil
}

func (t *touchID) withItem(ctx context.Context, id string, interactive bool, fn func(objc.ID) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	defer objcPool()()
	la := objc.ID(objc.GetClass("LAContext")).Send(objc.RegisterName("new"))
	defer la.Send(objc.RegisterName("release"))
	la.Send(objc.RegisterName("setLocalizedReason:"), nsString("解锁 SSH Guard 凭证保险库"))
	la.Send(objc.RegisterName("setLocalizedFallbackTitle:"), nsString(""))
	la.Send(objc.RegisterName("setInteractionNotAllowed:"), !interactive)
	invalidated := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(invalidated)
		defer objcPool()()
		la.Send(objc.RegisterName("invalidate"))
	})
	defer func() {
		if !stop() {
			<-invalidated
		}
	}()
	query := objc.ID(objc.GetClass("NSMutableDictionary")).Send(objc.RegisterName("dictionary"))
	t.set(query, "kSecClass", t.keys["kSecClassGenericPassword"])
	t.set(query, "kSecAttrService", nsString(touchIDService))
	t.set(query, "kSecAttrAccount", nsString(id))
	t.set(query, "kSecAttrAccessGroup", t.group)
	t.set(query, "kSecUseDataProtectionKeychain", t.keys["true"])
	t.set(query, "kSecUseAuthenticationContext", la)
	return fn(query)
}

func (t *touchID) set(query objc.ID, key string, value objc.ID) {
	query.Send(objc.RegisterName("setObject:forKey:"), value, t.keys[key])
}

func (t *touchID) protect(ctx context.Context, id string, key []byte) error {
	return t.withItem(ctx, id, false, func(query objc.ID) error {
		const biometryCurrentSet = 1 << 3
		access := t.accessControl(0, t.keys["kSecAttrAccessibleWhenUnlockedThisDeviceOnly"], biometryCurrentSet, nil)
		if access == 0 {
			return errQuickUnavailable
		}
		defer t.release(access)
		data := t.mutableData(0, len(key))
		if data == 0 {
			return errQuickUnavailable
		}
		defer t.release(data)
		t.setDataLength(data, len(key))
		buf := unsafe.Slice(t.mutableBytes(data), len(key))
		copy(buf, key)
		defer clear(buf)
		t.set(query, "kSecAttrAccessControl", access)
		t.set(query, "kSecValueData", data)
		return keychainStatus(t.add(query, nil))
	})
}

func (t *touchID) unprotect(ctx context.Context, id string) (key []byte, err error) {
	err = t.withItem(ctx, id, true, func(query objc.ID) error {
		t.set(query, "kSecReturnData", t.keys["true"])
		var data objc.ID
		status := t.copyMatching(query, &data)
		if data != 0 {
			defer t.release(data)
		}
		if err := keychainStatus(status); err != nil {
			return err
		}
		if data == 0 || t.dataLength(data) != quickKeyBytes {
			return errQuickUnavailable
		}
		key = append([]byte(nil), unsafe.Slice(t.dataBytes(data), quickKeyBytes)...)
		return nil
	})
	return key, err
}

func (t *touchID) remove(id string) error {
	return t.withItem(context.Background(), id, false, func(query objc.ID) error {
		status := t.delete(query)
		if status == -25300 {
			return nil
		}
		return keychainStatus(status)
	})
}

func keychainStatus(status int32) error {
	switch status {
	case 0:
		return nil
	case -25300:
		return errQuickMissing
	default:
		return fmt.Errorf("Touch ID / Keychain (%d)", status)
	}
}
