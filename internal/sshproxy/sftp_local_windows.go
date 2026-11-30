package sshproxy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"ssh-guard/internal/privatefile"

	"golang.org/x/sys/windows"
)

func openLocalRegular(path string) (*os.File, error) {
	return privatefile.OpenRegular(path)
}

func createPrivateLocal(path string) (*os.File, error) {
	return privatefile.Create(path, false)
}

func openBatchLocal(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}

func createBatchPrivateLocal(root *os.Root, name string) (*os.File, error) {
	parent, err := root.Open(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	descriptor, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;FA;;;%s)", user.User.Sid))
	if err != nil {
		return nil, err
	}
	filename, err := windows.NewNTUnicodeString(filepath.Base(name))
	if err != nil {
		return nil, err
	}
	oa := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(parent.Fd()), ObjectName: filename,
		Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE, SecurityDescriptor: descriptor,
	}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, windows.GENERIC_WRITE|windows.READ_CONTROL|windows.SYNCHRONIZE,
		&oa, &status, nil, windows.FILE_ATTRIBUTE_NORMAL, 0, windows.FILE_CREATE,
		windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	runtime.KeepAlive(parent)
	runtime.KeepAlive(descriptor)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), name)
	if err := privatefile.VerifyDACL(handle, user.User.Sid); err != nil {
		file.Close()
		return nil, errors.Join(err, root.Remove(name))
	}
	return file, nil
}

func publishLocal(staging, destination string, overwrite bool) error {
	return privatefile.Publish(staging, destination, overwrite)
}
