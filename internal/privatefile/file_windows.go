package privatefile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func Create(path string, readable bool) (*os.File, error) {
	return create(path, readable, 0)
}

// CreateWithReadSharing allows readers to inspect an active ciphertext file
// while keeping the same private ACL and denying concurrent writes and deletion.
func CreateWithReadSharing(path string) (*os.File, error) {
	return create(path, false, windows.FILE_SHARE_READ)
}

func create(path string, readable bool, share uint32) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	root := make([]uint16, 32768)
	if err := windows.GetVolumePathName(dir, &root[0], uint32(len(root))); err != nil {
		return nil, err
	}
	var flags uint32
	if err := windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return nil, err
	}
	if flags&windows.FILE_PERSISTENT_ACLS == 0 {
		return nil, errors.New("目标文件系统无法为临时文件保护访问权限")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	descriptor, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;FA;;;%s)", user.User.Sid))
	if err != nil {
		return nil, err
	}
	security := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: descriptor,
	}
	access := uint32(windows.GENERIC_WRITE | windows.READ_CONTROL)
	if readable {
		access |= windows.GENERIC_READ
	}
	handle, err := windows.CreateFile(name, access, share, &security, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	runtime.KeepAlive(descriptor)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(handle), path)
	if err := VerifyDACL(handle, user.User.Sid); err != nil {
		_ = f.Close()
		return nil, errors.Join(err, os.Remove(path))
	}
	return f, nil
}

func VerifyDACL(handle windows.Handle, user *windows.SID) error {
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	invalid := errors.New("目标文件系统未能应用私有访问权限")
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return invalid
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		return invalid
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(acl, 0, &ace); err != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
		return invalid
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if !sid.Equals(user) {
		return invalid
	}
	return nil
}

func Publish(staging, destination string, overwrite bool) error {
	src, err := windows.UTF16PtrFromString(staging)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	var flags uint32
	if overwrite {
		flags = windows.MOVEFILE_REPLACE_EXISTING
	}
	return windows.MoveFileEx(src, dst, flags)
}

func OpenRegular(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("本地源不是普通文件")
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(handle), path)
	opened, err := f.Stat()
	var attributes windows.ByHandleFileInformation
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) ||
		windows.GetFileInformationByHandle(handle, &attributes) != nil ||
		attributes.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = f.Close()
		return nil, errors.New("无法确认本地源文件类型，或文件已更改")
	}
	return f, nil
}
