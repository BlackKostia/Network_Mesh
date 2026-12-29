package vault

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// quietBoot says whether the place for the time before sign-in is there without
// a question: the installation of the service has made its folder.
const quietBoot = true

const bootName = "boot"

func systemHolders(service bool) []Holder {
	if in, err := svc.IsWindowsService(); err == nil && in || service {
		return []Holder{machine{}} // its account is not that of the user
	}
	return []Holder{account{}, machine{}}
}

func protect(b []byte, flags uint32) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptProtectData(&windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}, nil, nil, 0, nil, flags|windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte{}, unsafe.Slice(out.Data, out.Size)...), nil
}

func unprotect(b []byte) ([]byte, error) {
	if len(b) == 0 {
		return nil, ErrLost
	}
	var out windows.DataBlob
	err := windows.CryptUnprotectData(&windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	switch {
	case errors.Is(err, windows.ERROR_INVALID_DATA), errors.Is(err, windows.Errno(windows.NTE_BAD_KEY_STATE)):
		return nil, ErrLost // of another account or computer, or its password was reset
	case err != nil:
		return nil, fmt.Errorf("DPAPI: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte{}, unsafe.Slice(out.Data, out.Size)...), nil
}

// account encrypts the key for the user who is signed in.
type account struct{}

func (account) Name() string { return "account" }

func (account) Get(_ string, m *Meta, _ bool) ([]byte, error) { return unprotect(m.Blobs["account"]) }

func (account) Put(_ string, key []byte, m *Meta, _ bool) error {
	b, err := protect(key, 0)
	if err != nil {
		return err
	}
	if m.Blobs == nil {
		m.Blobs = map[string][]byte{}
	}
	m.Blobs["account"] = b
	return nil
}

// machine encrypts the key for this computer. That alone would let every
// account open it, so the file is in a folder that only the user and the
// service can read. It is apart from the data, or a copy of the data would take
// the key along.
type machine struct{}

func (machine) Name() string { return bootName }

func keysDir() (string, error) {
	d, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	return filepath.Join(d, "Netmost", "keys"), err
}

// machineDirs are the folders that this account may use, one for each user.
func machineDirs() []string {
	root, err := keysDir()
	if err != nil {
		return nil
	}
	l, _ := os.ReadDir(root)
	var out []string
	for _, e := range l {
		d := filepath.Join(root, e.Name())
		if _, err := os.ReadDir(d); err == nil && e.IsDir() && byAdmin(d) {
			out = append(out, d)
		}
	}
	return out
}

// byAdmin reports whether an administrator has made a folder. Any account can
// make folders in ProgramData.
func byAdmin(dir string) bool {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	o, _, err := sd.Owner()
	return err == nil && (o.IsWellKnown(windows.WinBuiltinAdministratorsSid) || o.IsWellKnown(windows.WinLocalSystemSid))
}

func (machine) Get(id string, _ *Meta, _ bool) ([]byte, error) {
	dirs := machineDirs()
	for _, d := range dirs {
		b, err := os.ReadFile(filepath.Join(d, id))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		return unprotect(b)
	}
	if len(dirs) == 0 {
		return nil, ErrNone
	}
	return nil, ErrLocked // the window brings it soon
}

func (machine) Put(id string, key []byte, _ *Meta, _ bool) error {
	dirs := machineDirs()
	if len(dirs) == 0 {
		return ErrNone
	}
	b, err := protect(key, windows.CRYPTPROTECT_LOCAL_MACHINE)
	if err != nil {
		return err
	}
	d := dirs[0]
	// An administrator can see the folders of several users.
	if u, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil {
		for _, x := range dirs {
			if filepath.Base(x) == u.User.Sid.String() {
				d = x
			}
		}
	}
	return WriteFile(filepath.Join(d, id), b)
}

// AllowService makes the folder for the key of the service, which has the
// account name. dir is the data directory, whose owner may use the folder as
// well. It runs as administrator.
func AllowService(dir, name string) error {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	user, _, err := sd.Owner()
	if err != nil {
		return err
	}
	owner := true
	if user.IsWellKnown(windows.WinBuiltinAdministratorsSid) || user.IsWellKnown(windows.WinLocalSystemSid) {
		t, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			return err
		}
		user, owner = t.User.Sid, false
	}
	service, _, _, err := windows.LookupSID("", name)
	if err != nil {
		return err
	}
	root, err := keysDir()
	if err != nil {
		return err
	}
	const admins = "O:BAD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	for _, x := range []struct{ dir, rights string }{
		{filepath.Dir(root), admins + "(A;;0x1200a9;;;BU)"},
		{root, admins + "(A;;0x1200a9;;;BU)"},
		// Modify, so that both can bring a key.
		{filepath.Join(root, user.String()), admins + "(A;OICI;0x1301bf;;;" + user.String() + ")(A;OICI;0x1301bf;;;" + service.String() + ")"},
	} {
		if err := ownDir(x.dir, x.rights); err != nil {
			return err
		}
	}
	// The key comes before the service starts, if this is the user and not
	// another administrator. A folder that belongs to the group of administrators
	// does not tell. Then only who can open the user's copy of the key is the
	// user: Open would replace the copy of somebody else, since an administrator
	// can also read the one of the service. A new key is left to the service.
	if t, err := windows.GetCurrentProcessToken().GetTokenUser(); err != nil || !t.User.Sid.Equals(user) {
		return nil
	}
	if !owner {
		m, err := (&Vault{dir: dir}).readMeta()
		if err != nil || m == nil {
			return nil
		}
		if key, err := (account{}).Get(m.ID, m, false); err != nil || !fits(m, key) {
			return nil
		}
	}
	Open(dir, false)
	return nil
}

// ownDir makes a folder with these rights from the first moment. One that is
// already there and not an administrator's was put there by somebody else.
func ownDir(dir, rights string) error {
	sd, err := windows.SecurityDescriptorFromString(rights)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	err = windows.CreateDirectory(name, &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd})
	if err == nil {
		return nil
	} else if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	if i, err := os.Lstat(dir); err != nil || !i.IsDir() || !byAdmin(dir) {
		return errors.Join(err, fmt.Errorf("%s was not made by an administrator; delete it and try again", dir))
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// ForgetService removes what AllowService has made for the user of the data
// directory, if the user can open the key without it.
func ForgetService(dir string) error {
	v := &Vault{dir: dir}
	m, err := v.readMeta()
	if err != nil || m == nil || len(m.Blobs["account"]) == 0 {
		return err
	}
	for _, d := range machineDirs() {
		if err := os.Remove(filepath.Join(d, m.ID)); err == nil {
			os.Remove(d) // stays if it has other keys
		}
	}
	return nil
}

// Helper is not used on this system.
func Helper([]string, io.Reader) error { return errors.New("not used on this system") }
