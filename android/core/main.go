//go:build android && cgo

// The Go part of the Android app: a library with a few functions for the
// Kotlin side, see Core.kt. Texts travel as UTF-8 bytes.
package main

//go:debug madvdontneed=1

/*
#cgo LDFLAGS: -llog
#include <jni.h>
#include <stdlib.h>

static jbyteArray toJava(JNIEnv *env, const void *b, int n) {
	jbyteArray a = (*env)->NewByteArray(env, n);
	if (a != NULL) (*env)->SetByteArrayRegion(env, a, 0, n, b);
	return a;
}
// The one Java object to ask, set by start.
static JavaVM *vm;
static jobject core;
static jmethodID owner;

static void remember(JNIEnv *env, jobject self) {
	(*env)->GetJavaVM(env, &vm);
	core = (*env)->NewGlobalRef(env, self);
	owner = (*env)->GetMethodID(env, (*env)->GetObjectClass(env, self), "owner", "(Z[BI[BII)[B");
}

// whose asks Core.owner and returns the length of the answer, or -1.
static int whose(int udp, void *src, int srcPort, void *dst, int dstPort, int size, int uid, void *out, int room) {
	JNIEnv *env;
	int n = -1, attached = 0;
	if (owner == NULL) return -1;
	if ((*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6) != JNI_OK) {
		if ((*vm)->AttachCurrentThread(vm, &env, NULL) != JNI_OK) return -1;
		attached = 1;
	}
	jbyteArray a = toJava(env, src, size), b = toJava(env, dst, size), r = NULL;
	if (a != NULL && b != NULL) r = (*env)->CallObjectMethod(env, core, owner, (jboolean)udp, a, srcPort, b, dstPort, uid);
	if ((*env)->ExceptionCheck(env)) {
		(*env)->ExceptionClear(env);
		r = NULL;
	}
	if (r != NULL) {
		n = (*env)->GetArrayLength(env, r);
		if (n > room) n = room;
		(*env)->GetByteArrayRegion(env, r, 0, n, out);
	}
	// A thread that Java does not know of must not stay so; the others keep
	// what is made here until they return.
	if (attached) {
		(*vm)->DetachCurrentThread(vm);
	} else {
		(*env)->DeleteLocalRef(env, a);
		(*env)->DeleteLocalRef(env, b);
		(*env)->DeleteLocalRef(env, r);
	}
	return n;
}
static int length(JNIEnv *env, jbyteArray a) { return (*env)->GetArrayLength(env, a); }
static void fromJava(JNIEnv *env, jbyteArray a, int n, void *b) { (*env)->GetByteArrayRegion(env, a, 0, n, b); }
*/
import "C"

import (
	"encoding/json"
	"log"
	"net/netip"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unsafe"

	"network-mesh/internal/pocket"
	"network-mesh/internal/vault"
)

func main() {}

var (
	once sync.Once
	m    *pocket.Manager
	bad  string // why there is no manager
)

func text(env *C.JNIEnv, a C.jbyteArray) string {
	n := C.length(env, a)
	if n == 0 {
		return ""
	}
	b := make([]byte, int(n))
	C.fromJava(env, a, n, unsafe.Pointer(&b[0]))
	return string(b)
}

func give(env *C.JNIEnv, s string) C.jbyteArray {
	b := append([]byte(s), 0) // never empty, so that it has an address
	return C.toJava(env, unsafe.Pointer(&b[0]), C.int(len(b)-1))
}

// whose finds the programs that may have opened a connection.
func whose(proto string, src, dst netip.AddrPort) ([]string, bool) {
	apps, ok := ask(proto, src, dst, -1)
	if apps == "?" { // Android up to 9 does not tell, but does not hide it either
		uid := pocket.ProcOwner(proto, src, dst)
		if uid < 0 {
			return nil, false
		}
		apps, ok = ask(proto, src, dst, uid)
	}
	return strings.Fields(apps), ok
}

func ask(proto string, src, dst netip.AddrPort, uid int) (string, bool) {
	udp := 0
	if proto == "udp" {
		udp = 1
	}
	a, b := src.Addr().AsSlice(), dst.Addr().AsSlice()
	if len(a) != len(b) {
		return "", false
	}
	out := make([]byte, 4096)
	n := C.whose(C.int(udp), unsafe.Pointer(&a[0]), C.int(src.Port()), unsafe.Pointer(&b[0]), C.int(dst.Port()), C.int(len(a)), C.int(uid),
		unsafe.Pointer(&out[0]), C.int(len(out)))
	if n < 0 {
		return "", false
	}
	return string(out[:n]), true
}

//export Java_io_github_blackkostia_networkmesh_Core_start
func Java_io_github_blackkostia_networkmesh_Core_start(env *C.JNIEnv, self C.jobject, dir, zone, id, key C.jbyteArray) C.jbyteArray {
	home, tz, keyID, secret := text(env, dir), text(env, zone), text(env, id), []byte(text(env, key))
	once.Do(func() {
		os.Setenv("HOME", home)
		os.Setenv("TMPDIR", home)
		log.SetOutput(os.Stderr)
		if l, err := time.LoadLocation(tz); err == nil {
			time.Local = l
		}
		// A phone ends programs that take much memory in the background.
		debug.SetGCPercent(50)
		debug.SetMemoryLimit(300 << 20)
		var err error
		if len(secret) == 0 { // then the ID says why
			err = vault.ErrLocked
			if keyID == "lost" {
				err = vault.ErrLost
			}
		}
		if m, err = pocket.New(home, vault.With(home, keyID, secret, err)); err != nil {
			bad = err.Error()
			return
		}
		C.remember(env, self)
		m.SetOwner(whose)
	})
	return give(env, bad)
}

//export Java_io_github_blackkostia_networkmesh_Core_call
func Java_io_github_blackkostia_networkmesh_Core_call(env *C.JNIEnv, self C.jobject, method, args C.jbyteArray) C.jbyteArray {
	if m == nil {
		b, _ := json.Marshal(map[string]any{"error": pocket.Error{Code: "settings", Detail: bad}})
		return give(env, string(b))
	}
	return give(env, m.Call(text(env, method), text(env, args)))
}

// newKey begins with another key for the saved secrets. The old one is lost, and
// the user has decided so. It returns what went wrong.
//
//export Java_io_github_blackkostia_networkmesh_Core_newKey
func Java_io_github_blackkostia_networkmesh_Core_newKey(env *C.JNIEnv, self C.jobject, id, key C.jbyteArray) C.jbyteArray {
	if m == nil {
		return give(env, bad)
	}
	if err := m.NewKey(text(env, id), []byte(text(env, key))); err != nil {
		return give(env, err.Error())
	}
	return give(env, "")
}

// plan waits until the VPN has to be another one than the one with number gen.
//
//export Java_io_github_blackkostia_networkmesh_Core_plan
func Java_io_github_blackkostia_networkmesh_Core_plan(env *C.JNIEnv, self C.jobject, gen C.jint) C.jbyteArray {
	if m == nil {
		return give(env, "{}")
	}
	p, _ := m.WaitPlan(int(gen))
	b, _ := json.Marshal(p)
	return give(env, string(b))
}

// tun takes over the descriptor of the VPN, or -1 when there is none any more.
//
//export Java_io_github_blackkostia_networkmesh_Core_tun
func Java_io_github_blackkostia_networkmesh_Core_tun(_ *C.JNIEnv, self C.jobject, fd C.jint) {
	if m == nil {
		return
	}
	if fd < 0 {
		m.SetTUN(nil)
		return
	}
	m.SetTUN(os.NewFile(uintptr(fd), "tun")) // Android opens it non-blocking
}
